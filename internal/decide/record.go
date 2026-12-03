package decide

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fsx"
)

// Record is one asked question as its record keeps it: the question's use,
// the SHA-256 of what was sent, never the text itself, which may be a
// private brief, and the answer. No key is ever in it.
type Record struct {
	At    time.Time `json:"at"`
	Use   string    `json:"use"`
	Input string    `json:"input_sha256"`
	// Item names a scoring set's item, the task a spawn or a resume's reroute
	// asked about, or the issue goblins decide triage read, as
	// owner/repository#number.
	Item string `json:"item,omitempty"`
	// Asked is the model asked, which Answer.Model may name more exactly.
	Asked string `json:"asked"`
	// CountedUSD is what the call counts against a scoring budget: its
	// reported cost, or its worst case when it reported none.
	CountedUSD float64 `json:"counted_usd"`
	Answer
}

// InputHash names what a question about state sent, for the record: the
// question's words and options as well as the state, so a reworded question
// is a new question and a scoring run asks it again.
func InputHash(question Question, state string) string {
	sent := sha256.New()
	fmt.Fprintf(sent, "%q\n%q\n", question.Use, question.Instructions)
	for _, option := range question.Options {
		fmt.Fprintf(sent, "%q %q\n", option.Value, option.Meaning)
	}
	fmt.Fprintf(sent, "%q", state)
	return hex.EncodeToString(sent.Sum(nil))
}

// Append adds one record to the JSON lines file at path.
func Append(path string, record Record) error {
	line, err := json.Marshal(record)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	file, err := fsx.OpenAppend(path, 0o644)
	if err != nil {
		return err
	}
	if _, err := file.Write(append(line, '\n')); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

// ReadRecords reads the JSON lines file at path; a missing one holds none.
func ReadRecords(path string) ([]Record, error) {
	file, err := fsx.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var records []Record
	lines := bufio.NewScanner(file)
	lines.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for number := 1; lines.Scan(); number++ {
		var record Record
		if err := json.Unmarshal(lines.Bytes(), &record); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, number, err)
		}
		records = append(records, record)
	}
	return records, lines.Err()
}
