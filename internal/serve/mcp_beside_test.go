package serve

import (
	"testing"

	"lapilli.dev/internal/verdict"
)

// An agent is told when a value beside its bounds can hold a rule's
// condition: those not well past aren't flickers then.
func TestMCPUnrecordedBeside(t *testing.T) {
	for _, beside := range []bool{true, false} {
		out := unrecordedOutOf(&unrecordedView{Unrecorded: verdict.Unrecorded{Beside: beside}})
		if out.Beside != beside {
			t.Errorf("beside %v: %v", beside, out.Beside)
		}
	}
}
