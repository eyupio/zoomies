package aicontext

import (
	"os"
	"strings"
	"testing"
)

func TestMaintenancePreservesOutsideTextAndRefusesAmbiguousOwnership(t *testing.T) {
	key, config := setupInputs()
	files, err := PlanManagedSetup(key, "owner/repo", config, []SetupFile{{Path: "ReadMe.MD", SHA: strings.Repeat("a", 40), Content: "# Project\nKeep this.\n"}})
	if err != nil {
		t.Fatal(err)
	}
	installed := []SetupFile{}
	for _, f := range files {
		installed = append(installed, SetupFile{Path: f.Path, SHA: strings.Repeat("b", 40), Mode: "100644", Content: f.Content})
	}
	removed, err := PlanMaintenance(key, "owner/repo", config, config, installed, files, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range removed {
		if f.Path == "ReadMe.MD" {
			if f.Delete || !strings.Contains(f.Content, "Keep this.") || strings.Contains(f.Content, "Zoomies AI Context") {
				t.Fatal("README removal destroyed user text or left badge")
			}
		}
	}
	original := installed[0].Content
	installed[0].Content = "custom file"
	if _, err := PlanMaintenance(key, "owner/repo", config, config, installed, nil, true); err == nil {
		t.Fatal("unknown operational file accepted")
	}
	installed[0].Content = original
	for _, text := range []string{managedStart, managedEnd + managedStart, managedStart + managedEnd + managedStart + managedEnd, "\x00"} {
		broken := append([]SetupFile{}, installed...)
		broken = append(broken, SetupFile{Path: "readme.markdown", SHA: strings.Repeat("c", 40), Content: text})
		if _, err := PlanMaintenance(key, "owner/repo", config, config, broken, files, true); err == nil {
			t.Fatal("ambiguous/binary document accepted")
		}
	}
}

// Installed workflows are verified byte for byte, so a template change must
// leave the previous one recognised: otherwise every enabled repository closes
// its access gate until somebody runs a repair.
func TestPreviousWorkflowIsRecognisedAsOlderAndNotAsAnEdit(t *testing.T) {
	key, config := setupInputs()
	current, err := SetupWorkflow(key, config)
	if err != nil {
		t.Fatal(err)
	}
	previous, err := PreviousSetupWorkflow(key, config)
	if err != nil {
		t.Fatal(err)
	}
	if previous == current {
		t.Fatal("the previous template must differ from the current one, or there is nothing to recognise")
	}
	if !IsOlderSetupWorkflow(key, config, previous) {
		t.Fatal("the previous template was not recognised")
	}
	if legacy, _ := LegacySetupWorkflow(key, config); !IsOlderSetupWorkflow(key, config, legacy) {
		t.Fatal("the initial template stopped being recognised")
	}
	for name, content := range map[string]string{"current": current, "edited": previous + "# edited\n", "empty": ""} {
		if IsOlderSetupWorkflow(key, config, content) {
			t.Errorf("%s workflow was treated as an older template", name)
		}
	}
}

func TestRepairUpgradesAPreviousWorkflowInsteadOfRefusingIt(t *testing.T) {
	key, config := setupInputs()
	files, err := PlanManagedSetup(key, "owner/repo", config, nil)
	if err != nil {
		t.Fatal(err)
	}
	previous, _ := PreviousSetupWorkflow(key, config)
	installed := []SetupFile{}
	for _, f := range files {
		content := f.Content
		if f.Path == WorkflowPath {
			content = previous
		}
		installed = append(installed, SetupFile{Path: f.Path, SHA: strings.Repeat("b", 40), Mode: "100644", Content: content})
	}
	changes, err := PlanMaintenance(key, "owner/repo", config, config, installed, nil, false)
	if err != nil {
		t.Fatalf("an older Zoomies workflow was refused as unowned: %v", err)
	}
	current, _ := SetupWorkflow(key, config)
	upgraded := false
	for _, c := range changes {
		if c.Path == WorkflowPath {
			upgraded = c.Content == current
		}
	}
	if !upgraded {
		t.Fatal("repair did not move the workflow to the current generator")
	}
}

// A release that takes a new version of an action changes the workflow it
// writes, and every repository that installed the earlier one still owns what
// it installed: reading it as somebody's edit would close its access gate
// until somebody ran a repair. The action versions are part of what an earlier
// release wrote, so the workflow carrying them is still recognised.
//
// The Enterprise Server workflow is the exception that proves the rule: it has
// always carried the versions that server bundles, and those have not moved,
// so there is no earlier set of versions for it to be recognised by.
func TestAWorkflowWithAnEarlierActionVersionIsStillRecognised(t *testing.T) {
	key, config := setupInputs()
	for i, pins := range olderActionPins {
		installed, err := setupWorkflowWithPins(key, config, pins)
		if err != nil {
			t.Fatal(err)
		}
		if !IsOlderSetupWorkflow(key, config, installed) {
			t.Errorf("the workflow with action versions %d was not recognised", i)
		}
		if edited := installed + "# edited\n"; IsOlderSetupWorkflow(key, config, edited) {
			t.Errorf("an edited workflow with action versions %d was recognised", i)
		}
	}
}

// A repository may have taken an action update that this release's template
// predates. Reinstalling regenerates the workflow around the pins rather than
// moving them backwards.
func TestReinstallKeepsTheActionVersionsTheRepositoryAlreadyPinned(t *testing.T) {
	key, config := setupInputs()
	files, err := PlanManagedSetup(key, "owner/repo", config, nil)
	if err != nil {
		t.Fatal(err)
	}
	newer := "actions/setup-node@" + strings.Repeat("d", 40) + " # v7.1.0"
	templatePin := ""
	installed := make([]SetupFile, 0, len(files))
	for _, f := range files {
		content := f.Content
		if f.Path == WorkflowPath {
			// The pin this test moves is whatever the template ships now, so a
			// release that takes a new version does not have to change it. Only
			// the action and its ref are replaced, so the line keeps the shape
			// the installer recognises.
			current := setupNodePin(f.Content)
			if current == "" {
				t.Fatal("the workflow template no longer contains the pin this test moves")
			}
			templatePin = current
			content = strings.Replace(f.Content, current, strings.TrimSpace(newer), 1)
			if content == f.Content {
				t.Fatal("the workflow template no longer contains the pin this test moves")
			}
		}
		installed = append(installed, SetupFile{Path: f.Path, SHA: strings.Repeat("b", 40), Mode: "100644", Content: content})
	}
	amended := config
	amended.SetupGeneration++
	changes, err := PlanMaintenance(key, "owner/repo", config, amended, installed, files, false)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, change := range changes {
		if change.Path == WorkflowPath {
			// The repository's own pin is in the file, and the one the template
			// ships is not: the reinstall regenerated the workflow around it.
			found = strings.Contains(change.Content, newer) && !strings.Contains(change.Content, templatePin)
		}
	}
	if !found {
		t.Fatal("reinstall moved the repository's pinned action backwards")
	}
}

// Every generation of script a release has shipped must stay recognised, in both
// hosting flavours and for the Zoomies-only workflow, which has no publish job.
func TestEveryOlderWorkflowGenerationStaysRecognisedAndDistinct(t *testing.T) {
	for name, edit := range map[string]func(*RepositoryKey, *Config){
		"github.com": func(*RepositoryKey, *Config) {},
		"enterprise": func(k *RepositoryKey, _ *Config) { k.GitHubHost = "github.example.org" },
		"zoomies-only": func(_ *RepositoryKey, c *Config) {
			c.Destination, c.UploadURL = Zoomies, "https://zoomies.example.org"+UploadPath
		},
		"a custom branch":  func(_ *RepositoryKey, c *Config) { c.SourceBranch = "release/1.x" },
		"custom exclusion": func(_ *RepositoryKey, c *Config) { c.Exclude = append(c.Exclude, "docs/**") },
	} {
		t.Run(name, func(t *testing.T) {
			key, config := setupInputs()
			edit(&key, &config)
			current, err := SetupWorkflow(key, config)
			if err != nil {
				t.Fatal(err)
			}
			seen := map[string]string{"current": current}
			for i := range olderGenerations {
				older, err := olderSetupWorkflow(key, config, i)
				if err != nil {
					t.Fatal(err)
				}
				label := olderGenerations[i].generate
				for other, w := range seen {
					if w == older {
						t.Errorf("%s is identical to %s: nothing to recognise", label, other)
					}
				}
				seen[label] = older
				if !IsOlderSetupWorkflow(key, config, older) {
					t.Errorf("%s was not recognised", label)
				}
			}
			legacy, err := LegacySetupWorkflow(key, config)
			if err != nil {
				t.Fatal(err)
			}
			if legacy != current && !IsOlderSetupWorkflow(key, config, legacy) {
				t.Error("the initial template stopped being recognised")
			}
			if IsOlderSetupWorkflow(key, config, current) {
				t.Error("the current workflow must not count as older")
			}
		})
	}
}

// The generator's lockfile is verified byte for byte as well, so a bump to it,
// such as the one that took handlebars to 4.7.10, has to leave the file it
// replaced recognised: otherwise every installed copy reads as an edit and its
// repository's access gate closes.
func TestEveryOlderGeneratorLockStaysRecognisedAndDistinct(t *testing.T) {
	current, err := setupTemplates.ReadFile("templates/package-lock.json")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{"current": string(current)}
	for _, name := range olderGeneratorLocks {
		older, err := setupTemplates.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for other, content := range seen {
			if content == string(older) {
				t.Errorf("%s is identical to %s: nothing to recognise", name, other)
			}
		}
		seen[name] = string(older)
		if !IsOlderGeneratorLock(string(older)) {
			t.Errorf("%s was not recognised", name)
		}
		if IsOlderGeneratorLock(string(older) + " ") {
			t.Errorf("an edited copy of %s was recognised", name)
		}
	}
	if IsOlderGeneratorLock(string(current)) || IsOlderGeneratorLock("") {
		t.Error("the current lockfile, or no file, was treated as an older one")
	}
	if previous, err := PreviousGeneratorLock(); err != nil || previous == string(current) {
		t.Errorf("the previous lockfile must be a different file from the current one: %v", err)
	}
}

// This repository's own installed copy moves only when a release reinstalls it,
// so it is a lockfile Zoomies really shipped. A change to the template that did
// not keep the file it replaced shows up here, before it closes the access gate
// of every repository that has the same copy.
func TestTheLockInstalledInThisRepositoryIsStillRecognised(t *testing.T) {
	installed, err := os.ReadFile("../../" + GeneratorLockPath)
	if err != nil {
		t.Fatal(err)
	}
	current, err := setupTemplates.ReadFile("templates/package-lock.json")
	if err != nil {
		t.Fatal(err)
	}
	if string(installed) != string(current) && !IsOlderGeneratorLock(string(installed)) {
		t.Errorf("%s is neither the current lockfile nor one in olderGeneratorLocks: keep the lockfile a change replaces", GeneratorLockPath)
	}
}

func TestRepairUpgradesAnEarlierGeneratorLockInsteadOfRefusingIt(t *testing.T) {
	key, config := setupInputs()
	files, err := PlanManagedSetup(key, "owner/repo", config, nil)
	if err != nil {
		t.Fatal(err)
	}
	previous, err := PreviousGeneratorLock()
	if err != nil {
		t.Fatal(err)
	}
	var installed []SetupFile
	var current string
	for _, f := range files {
		content := f.Content
		if f.Path == GeneratorLockPath {
			current, content = f.Content, previous
		}
		installed = append(installed, SetupFile{Path: f.Path, SHA: strings.Repeat("b", 40), Mode: "100644", Content: content})
	}
	changes, err := PlanMaintenance(key, "owner/repo", config, config, installed, nil, false)
	if err != nil {
		t.Fatalf("a lockfile an earlier Zoomies release wrote was refused as unowned: %v", err)
	}
	upgraded := false
	for _, c := range changes {
		if c.Path == GeneratorLockPath {
			upgraded = c.Content == current
		}
	}
	if !upgraded {
		t.Fatal("repair did not move the lockfile to the current one")
	}
	// An edit is still an edit.
	for i := range installed {
		if installed[i].Path == GeneratorLockPath {
			installed[i].Content = previous + " "
		}
	}
	if _, err := PlanMaintenance(key, "owner/repo", config, config, installed, nil, false); err == nil {
		t.Fatal("an edited lockfile was taken for an earlier release's")
	}
}

func TestMaintenanceAmendsAndRemovesTheGuideWhilePreservingCustomText(t *testing.T) {
	key, config := setupInputs()
	changes, err := PlanManagedSetup(key, "owner/repo", config, nil)
	if err != nil {
		t.Fatal(err)
	}
	var installed []SetupFile
	for _, change := range changes {
		content := change.Content
		if change.Path == ContextGuidePath {
			content = "Keep my guide introduction.\n\n" + content
		}
		installed = append(installed, SetupFile{Path: change.Path, Mode: "100644", SHA: strings.Repeat("a", 40), Content: content})
	}
	amended := config
	amended.Destination = Repository
	updated, err := PlanMaintenance(key, "owner/repo", config, amended, installed, changes, false)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, change := range updated {
		if change.Path == ContextGuidePath {
			found = strings.HasPrefix(change.Content, "Keep my guide introduction.\n\n") && !strings.Contains(change.Content, "context_overview")
		}
	}
	if !found {
		t.Fatal("amendment did not update the guide and preserve custom text")
	}
	removed, err := PlanMaintenance(key, "owner/repo", config, config, installed, changes, true)
	if err != nil {
		t.Fatal(err)
	}
	found = false
	for _, change := range removed {
		if change.Path == ContextGuidePath {
			found = !change.Delete && change.Content == "Keep my guide introduction.\n\n"
		}
	}
	if !found {
		t.Fatal("removal destroyed custom guide text or left managed instructions")
	}
}

func TestRepairMigratesAnOlderSetupToTheSharedGuide(t *testing.T) {
	key, config := setupInputs()
	changes, err := PlanManagedSetup(key, "owner/repo", config, nil)
	if err != nil {
		t.Fatal(err)
	}
	var installed []SetupFile
	for _, change := range changes {
		if change.Path == ContextGuidePath {
			continue
		}
		content := change.Content
		if assistantDocument(change.Path) {
			content = "Keep my instructions.\r\n\r\n" + managedBlock(repositoryFirstAssistantInstructions(key, "owner/repo", config), "\r\n") + "\r\n"
		}
		installed = append(installed, SetupFile{Path: change.Path, Mode: "100644", SHA: strings.Repeat("a", 40), Content: content})
	}
	updated, err := PlanMaintenance(key, "owner/repo", config, config, installed, changes, false)
	if err != nil {
		t.Fatal(err)
	}
	guide, entries := false, 0
	for _, change := range updated {
		if change.Path == ContextGuidePath {
			guide = strings.Contains(change.Content, "manifest.json")
		}
		switch change.Path {
		case "AGENTS.md":
			// The short entry point, in the file that holds it, with the
			// operator's own words kept and the long injected prompt gone.
			if !strings.Contains(change.Content, "Keep my instructions.\r\n\r\n") || !strings.Contains(change.Content, "## Zoomies AI Context") || strings.Contains(change.Content, "snapshot.json") {
				t.Fatal("repair lost custom instructions or retained the long injected prompt")
			}
			entries++
		case "CLAUDE.md":
			// The import that reaches AGENTS.md, and the operator's own words.
			if !strings.HasPrefix(change.Content, "@AGENTS.md\r\n") || !strings.Contains(change.Content, "Keep my instructions.") || strings.Contains(change.Content, "snapshot.json") {
				t.Fatal("repair lost custom instructions or retained the long injected prompt")
			}
			entries++
		}
	}
	if !guide || entries != 2 {
		t.Fatal("repair did not migrate the old setup to a shared guide")
	}
}

func TestAmendingAnEntirelyManagedGuidePreservesCRLF(t *testing.T) {
	key, config := setupInputs()
	old := managedBlock(AssistantInstructions(key, "owner/repo", config), "\r\n") + "\r\n"
	amended := config
	amended.Destination = Repository
	changes, err := PlanMaintenance(key, "owner/repo", config, amended, []SetupFile{{Path: ContextGuidePath, Mode: "100644", SHA: strings.Repeat("a", 40), Content: old}}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range changes {
		if change.Path == ContextGuidePath {
			if strings.Contains(strings.ReplaceAll(change.Content, "\r\n", ""), "\n") || strings.Contains(change.Content, "context_overview") {
				t.Fatal("guide amendment lost CRLF or retained the old destination")
			}
			return
		}
	}
	t.Fatal("guide amendment missing")
}

// setupNodePin is the action and ref of the setup-node line a workflow
// carries, whatever version it is pinned to.
func setupNodePin(workflow string) string {
	for _, m := range workflowActionUse.FindAllStringSubmatch(workflow, -1) {
		if m[2] == "actions/setup-node" {
			return m[2] + "@" + m[3] + m[4]
		}
	}
	return ""
}
