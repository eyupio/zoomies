package main

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	"github.com/eyupio/zoomies/internal/backend"
	"github.com/eyupio/zoomies/internal/config"
	"github.com/eyupio/zoomies/internal/naming"
)

func runHousekeeping(ctx context.Context, e *env, args []string) error {
	fs := newFlagSet(e, "zoomies housekeeping --repository <image-repository> [--apply]",
		"Review old Docker release images on this host, or remove them with explicit approval.")
	repo := fs.String("repository", "", "exact image repository, without a tag or digest")
	age := fs.Duration("older-than", backend.DefaultImageHousekeepingAge, "minimum age since the image was built")
	keep := fs.Int("keep", backend.DefaultImageHousekeepingKeep, "number of recent releases to retain per image variant (minimum 2)")
	apply := fs.Bool("apply", false, "remove eligible images after reviewing the preview and draining the host")
	dockerHost := fs.String("docker-host", "", "local Docker UNIX socket")
	cfgPath := fs.String("config", "", "local Zoomies configuration file")
	var protect []string
	fs.Func("protect", "image tag, digest reference or image ID to retain (repeatable)", func(ref string) error {
		if !naming.IsImageReference(ref) {
			return fmt.Errorf("expected a Docker image reference")
		}
		protect = append(protect, ref)
		return nil
	})
	fs.example("zoomies housekeeping --repository ghcr.io/eyupio/zoomies-runner-docker",
		"zoomies housekeeping --repository ghcr.io/eyupio/zoomies-runner-docker --apply")
	if err := fs.parse(args); err != nil {
		return err
	}
	if err := fs.noMoreArgs(); err != nil {
		return err
	}
	if *repo == "" || *keep < 2 || *age <= 0 {
		return usagef("housekeeping", "name a repository, keep at least two releases and use a positive age")
	}
	if *dockerHost == "" {
		cfg, err := config.Load(*cfgPath)
		if err != nil {
			return err
		}
		if layerSavedSettings(cfg, cfg.Agent.WorkDir) {
			return fmt.Errorf("could not read the saved Docker endpoint; specify the local socket with --docker-host")
		}
		*dockerHost = cfg.Agent.DockerHost
		if *dockerHost == "" {
			*dockerHost = backend.DetectDockerHost()[0]
		}
	}
	api, err := backend.NewAPIClient(*dockerHost)
	if err != nil {
		return err
	}
	if !filepath.IsAbs(api.SocketPath()) {
		return usagef("housekeeping", "select a local Docker UNIX socket with --docker-host")
	}
	fmt.Fprintf(e.out, "Docker socket %s\n", api.SocketPath())
	results, err := api.HousekeepImages(ctx, backend.ImageHousekeepingOptions{
		Repository: *repo,
		Before:     time.Now().Add(-*age),
		Keep:       *keep,
		Protect:    protect,
		Apply:      *apply,
	})
	for _, result := range results {
		fmt.Fprintf(e.out, "%s  %s  %s\n", result.Action, result.Reference, result.ID)
	}
	if err == nil && len(results) == 0 {
		fmt.Fprintln(e.out, "No eligible release images found.")
	}
	if err == nil && len(results) > 0 && !*apply {
		fmt.Fprintln(e.out, "Review the list and drain the host before using --apply. Pass --protect for any older pool pins.")
	}
	return err
}
