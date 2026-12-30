package hosttune

import (
	"context"
	"testing"
)

// The agent's unit sets ProtectKernelModules, which hides /lib/modules from it.
// The check gave up there, so a host that had been upgraded and was asking for a
// reboot said nothing about one, on every host with a native agent.
func TestAHostThatAsksForARebootSaysSoWhenItsKernelsAreHidden(t *testing.T) {
	for _, tc := range []struct {
		name   string
		asked  bool
		status Status
	}{
		{"the distribution asks for a reboot", true, Warn},
		{"nothing says either way", false, Skip},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := fake()
			f.commands["uname -r"] = "6.8.0-155-generic"
			if tc.asked {
				f.put("/var/run/reboot-required", "*** System restart required ***")
			}
			e := New(Options{System: f, OS: "linux"})
			e.Checks = kernelChecks()

			r := e.Run(context.Background(), Safe)
			if r.RebootPending != tc.asked {
				t.Errorf("reboot pending = %v, want %v", r.RebootPending, tc.asked)
			}
			for _, x := range r.Results {
				if x.ID == KernelPending && (x.Status != tc.status || x.Reason == "") {
					t.Errorf("%s is %s with the reason %q, want %s and a reason", x.ID, x.Status, x.Reason, tc.status)
				}
			}
		})
	}
}
