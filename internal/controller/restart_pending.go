package controller

import (
	"context"
	"fmt"
	"strings"

	"github.com/eyupio/zoomies/internal/config"
)

// restartPendingProblems says that saved settings are waiting for a restart.
//
// It is information rather than a warning: somebody chose this, and nothing is
// wrong until they forget it. What it guards against is the forgetting, on a
// page nobody opens once the change is made.
func (c *Controller) restartPendingProblems(ctx context.Context, out *[]Problem) error {
	rows, err := c.st.InstanceSettings(ctx)
	if err != nil {
		return fmt.Errorf("reading the stored settings: %w", err)
	}
	keys := config.PendingRestart(c.cfg(), rows, c.key)
	if len(keys) == 0 {
		return nil
	}
	names := make([]string, 0, len(keys))
	for _, key := range keys {
		if st, ok := config.LookupSetting(key); ok {
			names = append(names, st.Label)
		}
	}
	title, saved, it := fmt.Sprintf("%d settings are waiting for a restart", len(keys)), "are saved but not", "them"
	if len(keys) == 1 {
		title, saved, it = "One setting is waiting for a restart", "is saved but not", "it"
	}
	*out = append(*out, Problem{
		Code: "settings.restart_pending", Severity: config.SeverityInfo,
		Title: title,
		Detail: fmt.Sprintf("%s %s in force: the controller cannot apply %s to itself while it runs, so it is still using what it started with.",
			strings.Join(names, ", "), saved, it),
		Fix: c.RestartHint(),
	})
	return nil
}

// RestartHint is how to restart this controller, for the way it is run. The
// command for the wrong one names a unit or a container that is not there.
func (c *Controller) RestartHint() string {
	host := c.helperHostFacts()
	switch {
	case host.InContainer:
		return "On the controller's host, run `sudo zoomies deployment restart`, or `docker compose restart zoomies` in the folder that has its compose file. If a platform such as Coolify or Railway runs it, restart or redeploy it from there."
	case host.Systemd:
		return "On the controller's host, run `sudo systemctl restart zoomies`. If it does not run as that service, restart it the way it was started."
	default:
		return "On the controller's host, stop it and start it again the way it was started."
	}
}
