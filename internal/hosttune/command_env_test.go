package hosttune

import (
	"context"
	"runtime"
	"testing"
)

// From systemd 254 systemctl reports its own exit status to NOTIFY_SOCKET. The
// Zoomies units accept that socket from their main process only, so a host check
// that passed it on had systemd log a refusal for every command it ran, about
// forty lines each time, and those buried whatever else the host had to say.
func TestAHostCommandIsNotGivenTheServicesNotifySocket(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("systemd does not run here, and neither does sh")
	}
	t.Setenv("NOTIFY_SOCKET", "/run/systemd/notify")

	got, err := (LocalSystem{}).Run(context.Background(), "sh", "-c", `printf %s "$NOTIFY_SOCKET"`)
	if err != nil {
		t.Fatal(err)
	}
	if got != "" {
		t.Errorf("the command was given NOTIFY_SOCKET=%q; it would answer systemd in the service's name", got)
	}
}
