package supervisor

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleettree"
)

// The board lists each working goblin's screened pictures only with its
// token, one group per goblin, and draws each from the route its own chat
// reads it from; a sign-in screenshot of the same goblin is never named, and a
// goblin that is done has no group.
func TestHighlightsListAWorkingGoblinsScreenedPictures(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	userHome := t.TempDir()
	meta := treeGoblin(t, h.State, userHome, "painter", true)
	done := treeGoblin(t, h.State, userHome, "finished", false)
	stamp := time.Now().UTC().Format(time.RFC3339Nano)
	image := func(data string) string {
		return `{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + base64.StdEncoding.EncodeToString([]byte(data)) + `"}}`
	}
	appendEntries(t, filepath.Join(userHome, ".claude", "projects", "C--work-painter", "painter-conversation.jsonl"),
		`{"type":"assistant","uuid":"a1","timestamp":"`+stamp+`","message":{"id":"msg_1","model":"claude-opus-5-5","role":"assistant","content":[{"type":"tool_use","id":"toolu_R","name":"Read","input":{"file_path":"shots/after-phone.png"}},{"type":"tool_use","id":"toolu_S","name":"Read","input":{"file_path":"shots/sign-in.png"}}]}}`,
		`{"type":"user","uuid":"u1","timestamp":"`+stamp+`","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_R","content":[`+image("the after picture")+`]},{"type":"tool_result","tool_use_id":"toolu_S","content":[`+image("a sign-in page")+`]}]}}`)
	now := time.Now().UTC()
	store.db.Tasks[meta.ID] = Evaluation{Generation: meta.SpawnGen, Phase: "working", At: now}
	store.db.Tasks[done.ID] = Evaluation{Generation: done.SpawnGen, Phase: "done", At: now}
	if err := store.save(); err != nil {
		t.Fatal(err)
	}
	service := &Service{Store: store, Instance: "board-token", Options: Options{Tree: &fleettree.Reader{Home: userHome}}}
	service.readTrees(context.Background())
	handler := NewHTTP(service, "127.0.0.1:50000", nil)
	get := func(path string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		request := httptest.NewRequest("GET", "http://127.0.0.1:50000"+path, nil)
		request.RemoteAddr = "127.0.0.1:50001"
		handler.ServeHTTP(response, request)
		return response
	}

	// Act
	response := get("/api/highlights?token=board-token")
	refused := get("/api/highlights?token=another-board")

	// Assert
	if refused.Code != 403 {
		t.Errorf("a wrong token = %d; want 403", refused.Code)
	}
	var listed struct {
		Goblins []GoblinHighlights `json:"goblins"`
	}
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &listed) != nil {
		t.Fatalf("GET /api/highlights = %d %s", response.Code, response.Body)
	}
	if len(listed.Goblins) != 1 || listed.Goblins[0].Task != meta.ID || listed.Goblins[0].Generation != meta.SpawnGen || len(listed.Goblins[0].Pictures) != 1 {
		t.Fatalf("goblins = %+v; want the working goblin's one screened picture", listed.Goblins)
	}
	group, picture := listed.Goblins[0], listed.Goblins[0].Pictures[0]
	if picture.Name != "after-phone.png" || picture.Tool != "Read" {
		t.Errorf("picture = %+v; want the after picture by its file's name", picture)
	}
	drawn := get("/api/messages?task=" + meta.ID + "&generation=" + meta.SpawnGen + "&token=board-token&picture=" + url.QueryEscape(picture.ID) + "&conversation=" + url.QueryEscape(group.Conversation))
	if drawn.Code != 200 || drawn.Body.String() != "the after picture" {
		t.Errorf("its picture = %d %q; want the after picture from the chat's own route", drawn.Code, drawn.Body)
	}
}
