package change

import "testing"

func TestSource(t *testing.T) {
	plain, mcp, assistant := t.Context(), WithOrigin(t.Context(), MCP), WithOrigin(t.Context(), Assistant)
	for _, got := range [][2]string{
		{Source(plain, "api"), "api"},
		{Source(plain, "bulk"), "bulk"},
		{Source(mcp, "api"), "mcp"},
		{Source(mcp, "import"), "mcp.import"},
		{Source(assistant, "api"), "assistant"},
		{Source(WithOrigin(mcp, ""), "api"), "api"},
	} {
		if got[0] != got[1] {
			t.Errorf("got %q, want %q", got[0], got[1])
		}
	}
}
