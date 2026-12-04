package fleetlink

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/remoteaccess"
)

const (
	boardOrigin = "https://home.tail.example.ts.net:4311"
	boardHost   = "home.tail.example.ts.net"
	deskHost    = "desk.tail.example.ts.net"
	laptopHost  = "laptop.tail.example.ts.net"
)

type clock struct {
	mu sync.Mutex
	at time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *clock) pass(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}

// fleet is a board on the owner's tailnet, served as Tailscale Serve would
// reach it, with his desk and laptop as its peers, and a caller that reaches
// it at its private name from any of them.
type fleet struct {
	board  *Board
	clock  *clock
	caller *http.Client
}

func newFleet(t *testing.T) *fleet {
	t.Helper()
	c := &clock{at: time.Date(2026, 12, 1, 18, 0, 0, 0, time.UTC)}
	board := &Board{Dir: t.TempDir(), Now: c.now, Self: func(context.Context) (remoteaccess.Self, error) {
		return remoteaccess.Self{Host: boardHost, Peers: []string{deskHost, laptopHost}}, nil
	}}
	server := httptest.NewTLSServer(board)
	t.Cleanup(server.Close)
	transport := server.Client().Transport.(*http.Transport).Clone()
	address := server.Listener.Addr().String()
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}
	transport.TLSClientConfig.ServerName = "example.com"
	return &fleet{board: board, clock: c, caller: &http.Client{Transport: transport, Timeout: 10 * time.Second}}
}

// machine is one of his machines on the tailnet, with the board among its
// peers.
func machine(host string) remoteaccess.Self {
	return remoteaccess.Self{Host: host, Peers: []string{boardHost, deskHost, laptopHost}}
}

func (f *fleet) worker(dir string, reading Reading) *Worker {
	return &Worker{Dir: dir, Read: func() Reading { return reading }, Admit: func() (string, error) { return "", nil }, Now: f.clock.now, Caller: f.caller}
}

func (f *fleet) machines(t *testing.T) []MachineState {
	t.Helper()
	machines, err := f.board.Machines()
	if err != nil {
		t.Fatal(err)
	}
	return machines
}

// The owner's word on 2026-12-01 ("Yes, build it", #3031): goblins link
// prints a one-use link valid ten minutes, goblins join on the other
// machine trades keys with the board, and the board lists the machine as
// connected with its goblins and free memory while it beat within 35
// seconds, and out of reach after.
func TestAMachinePairsWithAOneUseLinkAndTheBoardHearsItsBeat(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := t.TempDir()
	link, err := f.board.NewLink(boardOrigin)
	if err != nil {
		t.Fatal(err)
	}
	f.clock.pass(9*time.Minute + 59*time.Second)

	// Act
	paired, joinErr := Join(context.Background(), desk, link, machine(deskHost), f.caller)
	before := f.machines(t)
	beatErr := f.worker(desk, Reading{Goblins: 2, FreeMemory: 8 << 30}).Beat(context.Background())
	after := f.machines(t)
	f.clock.pass(34 * time.Second)
	stillConnected := f.machines(t)
	f.clock.pass(time.Second)
	later := f.machines(t)

	// Assert
	if joinErr != nil || beatErr != nil {
		t.Fatalf("join: %v; beat: %v", joinErr, beatErr)
	}
	if paired.Name != "home" || paired.Machine != "desk" || paired.Origin != boardOrigin {
		t.Errorf("paired = %+v, want the desk working for home at its private origin", paired)
	}
	outOfReach := []MachineState{{Name: "desk", State: "out_of_reach"}}
	if !slices.Equal(before, outOfReach) {
		t.Errorf("before its first beat the board lists %+v, want %+v", before, outOfReach)
	}
	connected := []MachineState{{Name: "desk", State: "connected", Reading: Reading{Goblins: 2, FreeMemory: 8 << 30}}}
	if !slices.Equal(after, connected) {
		t.Errorf("after its beat the board lists %+v, want %+v", after, connected)
	}
	if !slices.Equal(stillConnected, connected) {
		t.Errorf("34 seconds after its beat the board lists %+v, want %+v", stillConnected, connected)
	}
	if !slices.Equal(later, outOfReach) {
		t.Errorf("35 seconds after its beat the board lists %+v, want %+v", later, outOfReach)
	}
}

// A link pairs one of his own machines once, within ten minutes, with the
// board it names; anything else is refused and pairs nothing.
func TestPairingIsRefused(t *testing.T) {
	for name, c := range map[string]struct {
		join   func(t *testing.T, f *fleet, link string) error
		want   string
		paired []string
	}{
		"an expired link": {
			join: func(t *testing.T, f *fleet, link string) error {
				f.clock.pass(10 * time.Minute)
				_, err := Join(context.Background(), t.TempDir(), link, machine(deskHost), f.caller)
				return err
			},
			want: "expired",
		},
		"a reused link": {
			join: func(t *testing.T, f *fleet, link string) error {
				if _, err := Join(context.Background(), t.TempDir(), link, machine(deskHost), f.caller); err != nil {
					t.Fatal(err)
				}
				_, err := Join(context.Background(), t.TempDir(), link, machine(laptopHost), f.caller)
				return err
			},
			want:   "paired a machine already",
			paired: []string{"desk"},
		},
		"a machine of another owner's": {
			join: func(t *testing.T, f *fleet, link string) error {
				_, err := Join(context.Background(), t.TempDir(), link, machine("shared.tail.example.ts.net"), f.caller)
				return err
			},
			want: "not one of the board owner's own machines",
		},
		"a board that is not one of his machines": {
			join: func(t *testing.T, f *fleet, link string) error {
				stranger := machine(deskHost)
				stranger.Peers = []string{laptopHost}
				_, err := Join(context.Background(), t.TempDir(), link, stranger, f.caller)
				return err
			},
			want: "not one of your own machines",
		},
		"a machine named as a place Runs on names (#3400)": {
			join: func(t *testing.T, f *fleet, link string) error {
				_, err := Join(context.Background(), t.TempDir(), link, machine("cloud.tail.example.ts.net"), f.caller)
				return err
			},
			want: "names a place Runs on keeps",
		},
		"a link the board did not make": {
			join: func(t *testing.T, f *fleet, link string) error {
				_, err := Join(context.Background(), t.TempDir(), strings.Replace(link, "#", "#x", 1), machine(deskHost), f.caller)
				return err
			},
			want: "not one this board made",
		},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			f := newFleet(t)
			link, err := f.board.NewLink(boardOrigin)
			if err != nil {
				t.Fatal(err)
			}

			// Act
			err = c.join(t, f, link)

			// Assert
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("join = %v, want a refusal that says %q", err, c.want)
			}
			var names []string
			for _, machine := range f.machines(t) {
				names = append(names, machine.Name)
			}
			if !slices.Equal(names, c.paired) {
				t.Errorf("the board lists %q, want %q", names, c.paired)
			}
		})
	}
}

// A machine keeps the board only once the board's answer is signed with the
// key the link names: a link whose key is not the board's pairs nothing on
// the machine.
func TestAMachineKeepsNoBoardWhoseKeyIsNotTheLinks(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := t.TempDir()
	link, err := f.board.NewLink(boardOrigin)
	if err != nil {
		t.Fatal(err)
	}
	other := link[:strings.LastIndex(link, ".")+1] + strings.Repeat("A", 43)

	// Act
	_, err = Join(context.Background(), desk, other, machine(deskHost), f.caller)

	// Assert
	if err == nil || !strings.Contains(err.Error(), "another key") {
		t.Errorf("join = %v, want it refused for the board's key", err)
	}
	if _, statErr := os.Stat(filepath.Join(desk, boardFile)); !os.IsNotExist(statErr) {
		t.Errorf("the machine kept a board: %v", statErr)
	}
}

// After pairing the board hears only calls its paired machine signed for
// that call, at about the board's time, and the machine trusts only answers
// the board's key signed.
func TestTheBoardAndItsMachineHearOnlyEachOthersSignedCalls(t *testing.T) {
	for name, c := range map[string]struct {
		change func(t *testing.T, f *fleet, desk string) *Worker
		want   string
	}{
		"a machine the board removed": {
			change: func(t *testing.T, f *fleet, desk string) *Worker {
				if err := f.board.Remove("desk"); err != nil {
					t.Fatal(err)
				}
				return f.worker(desk, Reading{})
			},
			want: "not paired",
		},
		"a machine with another key": {
			change: func(t *testing.T, f *fleet, desk string) *Worker {
				if err := os.Remove(filepath.Join(desk, keyFile)); err != nil {
					t.Fatal(err)
				}
				return f.worker(desk, Reading{})
			},
			want: "not paired",
		},
		"a machine whose clock is three minutes off": {
			change: func(t *testing.T, f *fleet, desk string) *Worker {
				off := &clock{at: f.clock.now().Add(3 * time.Minute)}
				w := f.worker(desk, Reading{})
				w.Now = off.now
				return w
			},
			want: "clocks",
		},
		"a board with another key": {
			change: func(t *testing.T, f *fleet, desk string) *Worker {
				if err := os.Remove(filepath.Join(f.board.Dir, keyFile)); err != nil {
					t.Fatal(err)
				}
				return f.worker(desk, Reading{})
			},
			want: "not signed with its key",
		},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			f := newFleet(t)
			desk := t.TempDir()
			link, err := f.board.NewLink(boardOrigin)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := Join(context.Background(), desk, link, machine(deskHost), f.caller); err != nil {
				t.Fatal(err)
			}
			w := c.change(t, f, desk)

			// Act
			err = w.Beat(context.Background())

			// Assert
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("beat = %v, want a refusal that says %q", err, c.want)
			}
		})
	}
}

// A signature holds for the one call it signed: the same signature on
// another body is refused and the board hears nothing.
func TestASignatureHoldsForItsOwnBodyAlone(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := t.TempDir()
	link, err := f.board.NewLink(boardOrigin)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Join(context.Background(), desk, link, machine(deskHost), f.caller); err != nil {
		t.Fatal(err)
	}
	key, err := deviceKey(desk)
	if err != nil {
		t.Fatal(err)
	}
	at := strconv.FormatInt(f.clock.now().Unix(), 10)
	path := remoteaccess.LinkPath + "beat"
	request := httptest.NewRequest("POST", boardOrigin+path, bytes.NewReader([]byte(`{"goblins":99}`)))
	request.Header.Set(machineHeader, "desk")
	request.Header.Set(signedAtHeader, at)
	request.Header.Set(signatureHeader, sign(key, "goblins-call", "POST", path, at, bodyHash([]byte(`{"goblins":0}`))))
	answer := httptest.NewRecorder()

	// Act
	f.board.ServeHTTP(answer, request)

	// Assert
	if answer.Code != http.StatusForbidden {
		t.Errorf("status %d, want 403", answer.Code)
	}
	if machines := f.machines(t); len(machines) != 1 || machines[0].State != "out_of_reach" {
		t.Errorf("the board lists %+v, want the desk unheard", machines)
	}
}

// A home that works for no board beats nothing.
func TestAHomeThatWorksForNoBoardBeatsNothing(t *testing.T) {
	// Arrange
	read := false
	w := &Worker{Dir: t.TempDir(), Read: func() Reading { read = true; return Reading{} }}

	// Act
	err := w.Beat(context.Background())

	// Assert
	if err != nil || read {
		t.Errorf("beat = %v, read = %v; want nothing done", err, read)
	}
}
