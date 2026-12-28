package hosttune

import (
	"strings"
	"testing"
)

// From systemd 254 systemctl reports its own exit status to NOTIFY_SOCKET. The
// Zoomies units accept that socket from their main process only, so a host check
// that passed it on had systemd log a refusal for every command it ran, about
// forty lines each time, and those buried whatever else the host had to say.
func TestAHostCommandIsNotGivenTheServicesNotifySocket(t *testing.T) {
	t.Setenv("NOTIFY_SOCKET", "/run/systemd/notify")

	got := "unset"
	for _, kv := range commandEnv() {
		// A name given twice has the value given last, as os/exec reads it.
		if v, ok := strings.CutPrefix(kv, "NOTIFY_SOCKET="); ok {
			got = v
		}
	}
	if got != "" {
		t.Errorf("a host command is given NOTIFY_SOCKET=%q; it would answer systemd in the service's name", got)
	}
}
