package scenario

import "testing"

// Guard: a capped run that dies faulting at address 0 in the runtime's own
// code is past the cap; a fault elsewhere, or at another address, isn't.
// The first is as Go 1.26.12 said it on Linux, past a 512 MiB cap.
func TestRuntimeFault(t *testing.T) {
	const head = "Processing test file: test.yaml\nSIGSEGV: segmentation violation\nPC=0x4358fd m=4 sigcode=1 addr="
	const gor = "\n\ngoroutine 0 gp=0x1ca8e5613860 m=4 mp=0x1ca8e564d808 [idle]:\n"
	for name, c := range map[string]struct {
		said string
		want bool
	}{
		"the GC's span queue":      {head + "0x0" + gor + "runtime.(*spanQueue).tryDrain(0x0?)\n", true},
		"as older releases say it": {head + "0x0\n\ngoroutine 0 [idle]:\nruntime.gcDrain()\n", true},
		"the program's own code":   {head + "0x0" + gor + "main.main()\nruntime.main()\n", false},
		"at another address":       {head + "0x18" + gor + "runtime.gcDrain()\n", false},
		"a panic":                  {"panic: runtime error: invalid memory address or nil pointer dereference\n[signal SIGSEGV: segmentation violation code=0x1 addr=0x0 pc=0x1]\n\ngoroutine 1 [running]:\nruntime.x()\n", false},
		"words alone":              {"SIGSEGV: segmentation violation\n", false},
	} {
		if got := runtimeFault.MatchString(c.said); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}
