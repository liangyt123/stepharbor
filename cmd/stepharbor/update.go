package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const releasesURL = "https://api.github.com/repos/liangyt123/stepharbor/releases/latest"
const releasePage = "https://github.com/liangyt123/stepharbor/releases"
const updateUsage = `Usage: stepharbor outdated [--offline]
       stepharbor update --check [--offline]
       stepharbor update --preview --to v0.x.y
       stepharbor update --apply --to v0.x.y
       stepharbor update --rollback --ref FULL_COMMIT_SHA
Checks report stable releases, not the newest commit. Preview does not install anything. Apply and rollback modify only clean committed go.mod/go.sum.`

var stableRelease = regexp.MustCompile(`^v[01]\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

type releaseCache struct {
	Checked time.Time `json:"checked"`
	Latest  string    `json:"latest,omitempty"`
	State   string    `json:"state"`
}

func validReleaseCache(c releaseCache) bool {
	return !c.Checked.IsZero() && (c.Latest == "" || stableRelease.MatchString(c.Latest)) &&
		(c.State == "ok" && c.Latest != "" || (c.State == "unavailable" || c.State == "no-release") && (c.State != "no-release" || c.Latest == ""))
}

func releaseRelation(current, latest string) string {
	if !stableRelease.MatchString(current) || !stableRelease.MatchString(latest) {
		return "unknown"
	}
	a, b := strings.Split(current[1:], "."), strings.Split(latest[1:], ".")
	for i := range a {
		if a[i] == b[i] {
			continue
		}
		if len(a[i]) < len(b[i]) || len(a[i]) == len(b[i]) && a[i] < b[i] {
			return "update-available"
		}
		return "ahead"
	}
	return "current"
}

// Do not use credentials or application metadata. Follow no redirects and bound
// the response independently of the server's Content-Length.
func fetchRelease(ctx context.Context, client *http.Client, endpoint string) (string, string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", "unavailable"
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "stepharbor-cli")
	resp, err := client.Do(req)
	if err != nil {
		return "", "unavailable"
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return "", "no-release"
	}
	if resp.StatusCode != http.StatusOK {
		return "", "unavailable"
	}
	const limit = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	var release struct {
		Tag        string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
	}
	if err != nil || len(raw) > limit || json.Unmarshal(raw, &release) != nil || release.Draft || release.Prerelease || !stableRelease.MatchString(release.Tag) {
		return "", "unavailable"
	}
	return release.Tag, "ok"
}

func cacheRelease(path string, c releaseCache) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".release-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := errors.Join(json.NewEncoder(f).Encode(c), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func lookupRelease(ctx context.Context, path string, now time.Time, offline, force bool, fetch func(context.Context) (string, string)) releaseCache {
	var c releaseCache
	if path != "" {
		if err := readBoundedJSON(path, 4096, &c); err != nil || !validReleaseCache(c) || c.Checked.After(now) {
			c = releaseCache{}
		}
	}
	interval := 24 * time.Hour
	if c.State == "unavailable" {
		interval = time.Hour
	}
	if offline || !force && !c.Checked.IsZero() && now.Sub(c.Checked) < interval {
		return c
	}
	latest, state := fetch(ctx)
	if state != "unavailable" {
		c.Latest = latest
	}
	c.State, c.Checked = state, now
	if path != "" {
		// Failure to write a cache must never break an otherwise usable CLI.
		_ = cacheRelease(path, c)
	}
	return c
}

func releaseInfo(ctx context.Context, offline, force bool) releaseCache {
	var path string
	if dir, err := os.UserCacheDir(); err == nil && dir != "" {
		path = filepath.Join(dir, "stepharbor", "release-v1.json")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return lookupRelease(ctx, path, time.Now().UTC(), offline || os.Getenv("STEPHARBOR_NO_UPDATE") == "1", force, func(ctx context.Context) (string, string) {
		return fetchRelease(ctx, client, releasesURL)
	})
}

// Automatic notices are only for interactive human development commands. In
// particular, never add network access to staged hooks or offline diagnostics.
func noticeAllowed(args []string, ci, disabled, terminal bool) bool {
	if ci || disabled || !terminal || len(args) == 0 {
		return false
	}
	for _, arg := range args[1:] {
		if arg == "--json" || arg == "--offline" || arg == "--non-interactive" || arg == "--staged" || arg == "--help" || arg == "-h" || arg == "help" {
			return false
		}
	}
	switch args[0] {
	case "init", "version", "help", "audit", "check":
		return true
	default:
		return false
	}
}

func notifyUpdate(ctx context.Context, args []string) {
	stdin, e1 := os.Stdin.Stat()
	stderr, e2 := os.Stderr.Stat()
	stdout, e3 := os.Stdout.Stat()
	terminal := e1 == nil && e2 == nil && e3 == nil && stdin.Mode()&os.ModeCharDevice != 0 && stderr.Mode()&os.ModeCharDevice != 0 && stdout.Mode()&os.ModeCharDevice != 0
	current := buildVersion()
	if !stableRelease.MatchString(current) || !noticeAllowed(args, os.Getenv("CI") != "" || os.Getenv("GITHUB_ACTIONS") != "", os.Getenv("STEPHARBOR_NO_UPDATE") == "1", terminal) {
		return
	}
	c := releaseInfo(ctx, false, false)
	if c.State == "ok" && releaseRelation(current, c.Latest) == "update-available" {
		fmt.Fprintf(os.Stderr, "StepHarbor CLI %s is available (installed %s). Review: stepharbor update --preview --to %s\n", c.Latest, current, c.Latest)
	}
}

func updateCommand(ctx context.Context, args []string) error {
	if args[0] == "update" && len(args) > 1 && (args[1] == "--apply" || args[1] == "--rollback") {
		return moduleUpdate(ctx, args[1:])
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	offline := flags.Bool("offline", false, "use cached release metadata only")
	check := flags.Bool("check", false, "check the latest stable release")
	preview := flags.Bool("preview", false, "show a non-mutating upgrade plan")
	to := flags.String("to", "", "explicit stable target version")
	if err := flags.Parse(args[1:]); errors.Is(err, flag.ErrHelp) {
		fmt.Println(updateUsage)
		return nil
	} else if err != nil || flags.NArg() != 0 || args[0] == "outdated" && (*check || *preview || *to != "") || args[0] == "update" && *check == *preview || !*preview && *to != "" {
		return errors.New(updateUsage)
	}
	if *preview && !stableRelease.MatchString(*to) {
		return errors.New("preview requires an explicit stable v0.x.y or v1.x.y target")
	}
	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	framework := "unknown"
	if raw, err := inspectGo(probeCtx, "", "list", "-mod=readonly", "-m", "-json", frameworkModule); err == nil {
		if m, err := decodeProjectModule(raw); err == nil {
			framework = m.Version
		}
	}
	cancel()
	current := buildVersion()
	if *preview {
		return json.NewEncoder(os.Stdout).Encode(map[string]any{
			"schema": 1, "cli": current, "framework": framework, "target": *to,
			"release_page": releasePage, "target_verified": false,
			"cli_install":       "go install " + frameworkModule + "/cmd/stepharbor@" + *to,
			"framework_upgrade": "go get " + frameworkModule + "@" + *to,
			"note":              "Plan only. Review the target release first. Install the CLI independently with CGO disabled. For a business upgrade, create a clean Git branch, review go.mod/go.sum and run tests; review Skill and CI separately. No automatic file, binary or data changes.",
		})
	}
	c := releaseInfo(ctx, *offline, true)
	if c.State == "" {
		c.State = "unknown"
	}
	cliState, frameworkState := "unknown", "unknown"
	if c.State == "ok" {
		cliState, frameworkState = releaseRelation(current, c.Latest), releaseRelation(framework, c.Latest)
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]any{
		"schema": 1, "cli": current, "framework": framework, "latest_stable": c.Latest, "checked": c.Checked, "release_state": c.State, "cli_state": cliState, "framework_state": frameworkState, "cached_only": *offline || os.Getenv("STEPHARBOR_NO_UPDATE") == "1", "release_page": releasePage,
	})
}
