// Package shippedtest stands in for GitHub's REST API in the tests of the
// shipped card: a reader that answers each path with what a test gave it, so
// no request leaves the process.
package shippedtest

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"

	"github.com/fpresta0607/code-goblins/internal/githubapi"
)

// GitHub answers each path it holds with that path's answer as JSON, and each
// other path with GitHub's own refusal of a missing page. A path in Failing
// fails with its error instead, as a read that never got through does.
type GitHub struct {
	mu      sync.Mutex
	Answers map[string]any
	Failing map[string]error
	asked   []string
}

// Get reads path into into.
func (g *GitHub) Get(_ context.Context, path string, into any) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.asked = append(g.asked, path)
	if err, isFailing := g.Failing[path]; isFailing {
		return err
	}
	answer, isHeld := g.Answers[path]
	if !isHeld {
		return &githubapi.Error{Method: http.MethodGet, Path: path, Status: http.StatusNotFound, Message: "Not Found"}
	}
	data, err := json.Marshal(answer)
	if err != nil {
		return fmt.Errorf("shippedtest: answer for %s: %w", path, err)
	}
	return json.Unmarshal(data, into)
}

// Asked lists the paths read so far, in order.
func (g *GitHub) Asked() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.asked...)
}

// Set holds answer for path, replacing what it held.
func (g *GitHub) Set(path string, answer any) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.Answers == nil {
		g.Answers = map[string]any{}
	}
	g.Answers[path] = answer
}
