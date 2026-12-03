package fleetlink

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/fpresta0607/code-goblins/internal/remoteaccess"
)

// Address is one of the owner's machines as he reaches it over SSH: the
// user to sign in as, "" for his SSH's own choice, and the machine's full
// name on his tailnet.
type Address struct {
	User string
	Host string
}

// sshUser is a user name ssh takes as one, which never starts with a
// dash, so it can never read as an option.
var sshUser = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*$`)

// ParseAddress reads the address he types to add a machine, such as
// you@desk: its host must be one of his own machines online on the tailnet
// self reads, untagged, by its name there or its full name, so every call
// to it stays on his tailnet.
func ParseAddress(text string, self remoteaccess.Self) (Address, error) {
	text = strings.TrimSpace(text)
	user, host := "", text
	if at := strings.LastIndex(text, "@"); at >= 0 {
		user, host = text[:at], text[at+1:]
		if host != "" && !sshUser.MatchString(user) {
			return Address{}, fmt.Errorf("%q is not a user name to sign in to that machine as", user)
		}
	}
	if host == "" {
		return Address{}, errors.New("Type the address you sign in to that machine with over SSH, such as you@desk")
	}
	host = strings.ToLower(host)
	for _, peer := range self.Peers {
		if host == peer || host == shortName(peer) {
			return Address{User: user, Host: peer}, nil
		}
	}
	return Address{}, fmt.Errorf("%s is not one of your own machines online on this PC's tailnet, untagged: sign it in to Tailscale with your account, then add it by its name there", host)
}

// Name is the machine's name on the tailnet, the one the board lists.
func (a Address) Name() string {
	return shortName(a.Host)
}

func (a Address) String() string {
	if a.User == "" {
		return a.Host
	}
	return a.User + "@" + a.Host
}
