package appimage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const releaseMarker = "<!-- appimage-packager:versioned -->"

type release struct {
	ID         int64     `json:"id"`
	Tag        string    `json:"tag_name"`
	Body       string    `json:"body"`
	Draft      bool      `json:"draft"`
	Prerelease bool      `json:"prerelease"`
	Published  time.Time `json:"published_at"`
}

// Pass structured JSON directly to gh; never interpolate release metadata into
// shell commands. gh is needed only for optional publishing and cleanup.
type releaseRunner func(context.Context, []byte, ...string) ([]byte, error)

func runGH(ctx context.Context, input []byte, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Stdin = bytes.NewReader(input)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("gh %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return output, nil
}

var repositoryPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
var versionTagPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)

func listReleases(ctx context.Context, run releaseRunner, repo string) ([]release, error) {
	if !repositoryPattern.MatchString(repo) {
		return nil, errors.New("publishing and cleanup require GITHUB_REPOSITORY=owner/repo")
	}
	data, err := run(ctx, nil, "api", "repos/"+repo+"/releases?per_page=100", "--paginate", "--slurp")
	if err != nil {
		return nil, err
	}
	var pages [][]release
	if err := json.Unmarshal(data, &pages); err != nil {
		return nil, fmt.Errorf("decode releases: %w", err)
	}
	var all []release
	for _, page := range pages {
		all = append(all, page...)
	}
	return all, nil
}

func upsertRelease(ctx context.Context, run releaseRunner, repo, tag, title string, versioned bool, existing []release) (release, error) {
	body := "AppImage build: " + title
	makeLatest := "true"
	if versioned {
		body += "\n\n" + releaseMarker
		makeLatest = "false"
	}
	payload := map[string]any{"tag_name": tag, "name": title, "body": body, "draft": false, "prerelease": false, "make_latest": makeLatest}
	method := "POST"
	endpoint := "repos/" + repo + "/releases"
	for _, r := range existing {
		if r.Tag == tag {
			if versioned && !strings.Contains(r.Body, releaseMarker) {
				return release{}, fmt.Errorf("refusing to replace unmanaged release %q", tag)
			}
			if r.Draft || r.Prerelease {
				return release{}, fmt.Errorf("refusing to replace draft or prerelease %q", tag)
			}
			method = "PATCH"
			endpoint += "/" + strconv.FormatInt(r.ID, 10)
			break
		}
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return release{}, err
	}
	output, err := run(ctx, data, "api", endpoint, "--method", method, "--input", "-")
	if err != nil {
		return release{}, err
	}
	var result release
	if err := json.Unmarshal(output, &result); err != nil {
		return release{}, err
	}
	if result.ID == 0 || result.Tag != tag {
		return release{}, errors.New("invalid release API response")
	}
	return result, nil
}

func publish(ctx context.Context, run releaseRunner, repo, name, v, artifact string, versioned bool, keep int) error {
	if keep < 0 {
		return errors.New("keep-releases must be nonnegative")
	}
	if versioned && !versionTagPattern.MatchString(v) {
		return fmt.Errorf("version %q cannot be used in a release tag", v)
	}
	files := []string{artifact}
	if st, err := os.Stat(artifact + ".zsync"); err == nil && st.Mode().IsRegular() {
		files = append(files, artifact+".zsync")
	}
	// Resolve absolute paths so filenames cannot be interpreted as CLI options.
	for i, file := range files {
		p, err := filepath.Abs(file)
		if err != nil {
			return err
		}
		st, err := os.Stat(p)
		if err != nil {
			return err
		}
		if !st.Mode().IsRegular() || st.Size() == 0 {
			return fmt.Errorf("invalid release artifact %q", p)
		}
		files[i] = p
	}
	existing, err := listReleases(ctx, run, repo)
	if err != nil {
		return err
	}
	// Archive first; only move latest to the new version after its assets upload.
	tags := []string{"latest"}
	if versioned {
		tags = append([]string{"v" + v}, tags...)
	}
	for _, tag := range tags {
		r, err := upsertRelease(ctx, run, repo, tag, name+" AppImage "+v, tag != "latest", existing)
		if err != nil {
			return err
		}
		args := []string{"release", "upload", r.Tag, "--repo", repo, "--clobber"}
		args = append(args, files...)
		if _, err := run(ctx, nil, args...); err != nil {
			return fmt.Errorf("upload %s: %w", tag, err)
		}
	}
	if keep > 0 {
		return cleanup(ctx, run, repo, keep, false)
	}
	return nil
}

func cleanup(ctx context.Context, run releaseRunner, repo string, keep int, dryRun bool) error {
	if keep < 0 {
		return errors.New("keep-releases must be nonnegative")
	}
	if keep == 0 {
		fmt.Println("Release cleanup disabled (keep=0)")
		return nil
	}
	all, err := listReleases(ctx, run, repo)
	if err != nil {
		return err
	}
	var managed []release
	for _, r := range all {
		if r.Tag != "latest" && !r.Draft && !r.Prerelease && strings.HasPrefix(r.Tag, "v") && versionTagPattern.MatchString(strings.TrimPrefix(r.Tag, "v")) && strings.Contains(r.Body, releaseMarker) {
			managed = append(managed, r)
		}
	}
	sort.Slice(managed, func(i, j int) bool {
		if managed[i].Published.Equal(managed[j].Published) {
			return managed[i].ID > managed[j].ID
		}
		return managed[i].Published.After(managed[j].Published)
	})
	if len(managed) <= keep {
		return nil
	}
	for _, r := range managed[keep:] {
		if dryRun {
			fmt.Println("Would delete release", r.Tag)
			continue
		}
		fmt.Println("Deleting release", r.Tag)
		if _, err := run(ctx, nil, "release", "delete", r.Tag, "--repo", repo, "--yes"); err != nil {
			return err
		}
	}
	return nil
}

func runCleanup(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("appimage cleanup", flag.ContinueOnError)
	keep := fs.Int("keep", 0, "number of managed versioned releases to retain; 0 disables deletion")
	repo := fs.String("repo", os.Getenv("GITHUB_REPOSITORY"), "GitHub owner/repo")
	dryRun := fs.Bool("dry-run", false, "list releases that would be deleted")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("unexpected cleanup arguments")
	}
	return cleanup(ctx, runGH, *repo, *keep, *dryRun)
}
