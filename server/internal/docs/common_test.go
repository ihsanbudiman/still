package docs

import "testing"

func TestCommonStartAndEndUseRunes(t *testing.T) {
	if got := commonStart("🙂猫cat", "🙂猫dog"); got != 2 {
		t.Fatalf("commonStart = %d, want 2", got)
	}
	if got := commonEnd("cat🙂猫", "dog🙂猫"); got != 2 {
		t.Fatalf("commonEnd = %d, want 2", got)
	}
	if got := commonStart("", "cat"); got != 0 {
		t.Fatalf("commonStart of empty string = %d, want 0", got)
	}
	if got := commonEnd("cat", ""); got != 0 {
		t.Fatalf("commonEnd of empty string = %d, want 0", got)
	}
}
