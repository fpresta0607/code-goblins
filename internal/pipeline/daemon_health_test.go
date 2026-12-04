package pipeline

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// fakeDaemonToken is the token the stand-in daemon's endpoint names.
const fakeDaemonToken = "stand-in-token"

// serveFakeDaemon stands in for the gate daemon's endpoint under root, as
// no-mistakes serves it: a Unix socket on Unix, and on Windows a loopback
// port its endpoint file names with a token every connection sends first. It
// answers each request with reply, or with nothing while reply is empty, and
// hands each request it read to requests.
func serveFakeDaemon(t *testing.T, root, reply string) <-chan map[string]any {
	t.Helper()
	endpoint := filepath.Join(root, "socket")
	var listener net.Listener
	var err error
	if runtime.GOOS == "windows" {
		listener, err = net.Listen("tcp", "127.0.0.1:0")
		if err == nil {
			err = os.WriteFile(endpoint, fmt.Appendf(nil, "%s\n%s\n%d", listener.Addr(), fakeDaemonToken, os.Getpid()), 0o600)
		}
	} else {
		listener, err = net.Listen("unix", endpoint)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	requests := make(chan map[string]any, 4)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				reader := bufio.NewReader(conn)
				if runtime.GOOS == "windows" {
					if token, err := reader.ReadString('\n'); err != nil || strings.TrimSpace(token) != fakeDaemonToken {
						return
					}
				}
				line, err := reader.ReadBytes('\n')
				if err != nil {
					return
				}
				var request map[string]any
				if json.Unmarshal(line, &request) == nil {
					requests <- request
				}
				if reply == "" {
					_, _ = reader.ReadByte()
					return
				}
				_, _ = conn.Write([]byte(reply + "\n"))
			}()
		}
	}()
	return requests
}

// A health call asks the daemon's own endpoint for its health with no process
// started, and passes only on the daemon's ok.
func TestHealthPassesOnlyOnTheDaemonsOk(t *testing.T) {
	for _, testCase := range []struct {
		name, reply string
		isServed    bool
		wantErr     string
	}{
		{name: "the daemon says ok", isServed: true, reply: `{"jsonrpc":"2.0","result":{"status":"ok"},"id":1}`},
		{name: "the daemon refuses", isServed: true, reply: `{"jsonrpc":"2.0","error":{"code":-32601,"message":"busy"},"id":1}`, wantErr: "refused the health call: busy"},
		{name: "the daemon says something else", isServed: true, reply: `{"jsonrpc":"2.0","result":{"status":"starting"},"id":1}`, wantErr: "not ok"},
		{name: "the daemon answers nothing in time", isServed: true, wantErr: "read the health reply"},
		{name: "no daemon serves", wantErr: "cannot be reached"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			// Arrange
			// A Unix socket's path has room for about a hundred bytes, which a
			// test's own temporary folder can pass on macOS.
			root, err := os.MkdirTemp("", "nm")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.RemoveAll(root) })
			var requests <-chan map[string]any
			if testCase.isServed {
				requests = serveFakeDaemon(t, root, testCase.reply)
			}
			// A daemon that answers nothing holds the call until its deadline,
			// which that case means to run out; every other call ends well
			// inside a minute.
			deadline := time.Minute
			if testCase.isServed && testCase.reply == "" {
				deadline = 2 * time.Second
			}
			ctx, cancel := context.WithTimeout(t.Context(), deadline)
			defer cancel()

			// Act
			err = Reader{Root: root}.Health(ctx)

			// Assert
			if testCase.wantErr == "" && err != nil || testCase.wantErr != "" && (err == nil || !strings.Contains(err.Error(), testCase.wantErr)) {
				t.Fatalf("health = %v, want %q", err, testCase.wantErr)
			}
			if testCase.isServed {
				select {
				case request := <-requests:
					if request["method"] != "health" || request["jsonrpc"] != "2.0" {
						t.Fatalf("request = %v, want a JSON-RPC health call", request)
					}
				case <-time.After(time.Minute):
					t.Fatal("the daemon read no request")
				}
			}
		})
	}
}
