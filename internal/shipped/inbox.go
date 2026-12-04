package shipped

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fsx"
)

// Landing is a pull request that merged, which goblins pr merge files for the
// supervisor to make a card of, and goblins pr train for each car it landed,
// with the train and the train's own pull request.
type Landing struct {
	Repository string `json:"repository"`
	Number     int    `json:"number"`
	URL        string `json:"url"`
	Title      string `json:"title"`
	Train      string `json:"train,omitempty"`
	TrainPR    string `json:"train_pr,omitempty"`
}

// Filed is a file of the inbox: the landing it holds, or why it cannot be
// read.
type Filed struct {
	Path string
	Landing
	Err error
}

// Inbox is the folder of landings under stateDir that no card was made of yet.
func Inbox(stateDir string) string { return filepath.Join(stateDir, "shipped-inbox") }

// NewLanding is the landing of the pull request at address, a github.com
// pull request's.
func NewLanding(address, title string) (Landing, error) {
	parsed, err := url.Parse(address)
	if err != nil || parsed.Host != "github.com" {
		return Landing{}, fmt.Errorf("%s is not a github.com pull request", address)
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(parts) != 4 || parts[2] != "pull" || parts[0] == "" || parts[1] == "" {
		return Landing{}, fmt.Errorf("%s is not a pull request's address", address)
	}
	number, err := strconv.Atoi(parts[3])
	if err != nil {
		return Landing{}, fmt.Errorf("%s names no pull request number: %w", address, err)
	}
	return Landing{Repository: parts[0] + "/" + parts[1], Number: number, URL: address, Title: title}, nil
}

// WriteLanding files landing in stateDir's inbox, whole or not at all.
func WriteLanding(stateDir string, landing Landing) error {
	data, err := json.Marshal(landing)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(Inbox(stateDir), 0o700); err != nil {
		return err
	}
	name := fmt.Sprintf("%s-%d-%d.json", strings.ReplaceAll(landing.Repository, "/", "-"), landing.Number, time.Now().UnixNano())
	return fsx.AtomicWriteFile(filepath.Join(Inbox(stateDir), name), append(data, '\n'))
}

// ReadInbox lists the landings filed in stateDir's inbox, oldest name first.
// A file that cannot be read is listed with its error, so its reader can say
// so and take it away.
func ReadInbox(stateDir string) ([]Filed, error) {
	entries, err := os.ReadDir(Inbox(stateDir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var filed []Filed
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		file := Filed{Path: filepath.Join(Inbox(stateDir), entry.Name())}
		data, err := fsx.ReadFile(file.Path)
		if err == nil {
			err = json.Unmarshal(data, &file.Landing)
		}
		if err == nil && (file.Repository == "" || file.Number <= 0) {
			err = errors.New("it names no pull request")
		}
		if err != nil {
			file.Err = fmt.Errorf("read the landing %s: %w", file.Path, err)
		}
		filed = append(filed, file)
	}
	return filed, nil
}
