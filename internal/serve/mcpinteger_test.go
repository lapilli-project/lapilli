package serve

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A client may write a whole number as 4.0 or 4e0, which JSON Schema takes
// for an integer: the tools take it too (the SDK's v1.9.0 didn't).
func TestMCPWholeNumbers(t *testing.T) {
	parallel(t)
	s, _ := server(t, func(c *Config) { c.UserHeader = "X-Forwarded-Email" })
	raw := ""
	if err := s.look(context.Background(), &raw); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	cs := connect(t, ts.URL, "ana@example.com")
	for _, args := range []string{`{"weeks":4,"limit":30}`, `{"weeks":4.0,"limit":30.0}`, `{"weeks":4e0,"limit":3e1}`} {
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "rules", Arguments: json.RawMessage(args)})
		if err != nil {
			t.Errorf("rules %s: %v", args, err)
		} else if res.IsError {
			b, _ := json.Marshal(res.Content)
			t.Errorf("rules %s: %s", args, b)
		}
	}
}
