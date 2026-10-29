package appimage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func releasesJSON(rs []release) []byte { data, _ := json.Marshal([][]release{rs}); return data }
func TestCleanupRetention(t *testing.T) {
	for _, keep := range []int{0, 5, 10} {
		for _, dry := range []bool{false, true} {
			t.Run(fmt.Sprintf("keep=%d/dry=%t", keep, dry), func(t *testing.T) {
				var rs []release
				for i := 1; i <= 13; i++ {
					rs = append(rs, release{ID: int64(i), Tag: fmt.Sprintf("v1.%d", i), Body: releaseMarker, Published: time.Unix(int64(i), 0)})
				}
				rs = append(rs, release{Tag: "latest", Body: releaseMarker}, release{Tag: "vmanual"}, release{Tag: "vpreview", Body: releaseMarker, Prerelease: true}, release{Tag: "vdraft", Body: releaseMarker, Draft: true}, release{Tag: "other", Body: releaseMarker})
				var deleted []string
				calls := 0
				run := func(_ context.Context, _ []byte, args ...string) ([]byte, error) {
					calls++
					if args[0] == "api" {
						if !reflect.DeepEqual(args, []string{"api", "repos/owner/repo/releases?per_page=100", "--paginate", "--slurp"}) {
							t.Fatal(args)
						} // Emulate multiple API pages.
						data, _ := json.Marshal([][]release{rs[:5], rs[5:]})
						return data, nil
					}
					if !reflect.DeepEqual(args, []string{"release", "delete", args[2], "--repo", "owner/repo", "--yes"}) {
						t.Fatal(args)
					}
					deleted = append(deleted, args[2])
					return nil, nil
				}
				if err := cleanup(context.Background(), run, "owner/repo", keep, dry); err != nil {
					t.Fatal(err)
				}
				if keep == 0 {
					if calls != 0 {
						t.Fatal("disabled cleanup contacted GitHub")
					}
					return
				}
				expected := 13 - keep
				if dry {
					expected = 0
				}
				if len(deleted) != expected {
					t.Fatal(deleted)
				}
				for i, tag := range deleted {
					if tag != fmt.Sprintf("v1.%d", 13-keep-i) {
						t.Fatal(deleted)
					}
				}
			})
		}
	}
}
func TestPublishLatestAndVersioned(t *testing.T) {
	for _, versioned := range []bool{false, true} {
		t.Run(fmt.Sprint(versioned), func(t *testing.T) {
			dir := t.TempDir()
			artifact := filepath.Join(dir, "Example-x86_64.AppImage")
			os.WriteFile(artifact, []byte("image"), 0600)
			os.WriteFile(artifact+".zsync", []byte("sync"), 0600)
			var uploaded []string
			var tags []string
			var payloads []map[string]any
			run := func(_ context.Context, input []byte, args ...string) ([]byte, error) {
				if args[0] == "release" {
					if args[1] != "upload" || !reflect.DeepEqual(args[3:], []string{"--repo", "owner/repo", "--clobber", artifact, artifact + ".zsync"}) {
						t.Fatal(args)
					}
					uploaded = append(uploaded, args[2])
					return nil, nil
				}
				if input == nil {
					return releasesJSON([]release{{ID: 9, Tag: "latest"}}), nil
				}
				var p map[string]any
				if err := json.Unmarshal(input, &p); err != nil {
					t.Fatal(err)
				}
				payloads = append(payloads, p)
				tag := p["tag_name"].(string)
				tags = append(tags, tag)
				if tag == "latest" {
					if !reflect.DeepEqual(args, []string{"api", "repos/owner/repo/releases/9", "--method", "PATCH", "--input", "-"}) {
						t.Fatal(args)
					}
				} else {
					if args[3] != "POST" {
						t.Fatal(args)
					}
				}
				data, _ := json.Marshal(release{ID: 10, Tag: tag})
				return data, nil
			}
			if err := publish(context.Background(), run, "owner/repo", "Example", "1.2.3", artifact, versioned, 0); err != nil {
				t.Fatal(err)
			}
			expected := []string{"latest"}
			if versioned {
				expected = []string{"v1.2.3", "latest"}
			}
			if !reflect.DeepEqual(tags, expected) || !reflect.DeepEqual(uploaded, expected) {
				t.Fatalf("tags=%v uploads=%v", tags, uploaded)
			}
			for _, p := range payloads {
				if p["tag_name"] == "latest" {
					if p["make_latest"] != "true" {
						t.Fatal(p)
					}
				} else {
					if p["make_latest"] != "false" || !strings.Contains(p["body"].(string), releaseMarker) {
						t.Fatal(p)
					}
				}
			}
		})
	}
}
func TestPublishFailureDoesNotCleanup(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "image")
	os.WriteFile(file, []byte("image"), 0600)
	listCalls := 0
	run := func(_ context.Context, input []byte, args ...string) ([]byte, error) {
		if input != nil {
			return []byte(`{"id":1,"tag_name":"v1.0"}`), nil
		}
		if args[0] == "api" {
			listCalls++
			return releasesJSON(nil), nil
		}
		if args[1] != "upload" {
			t.Fatal("unexpected deletion", args)
		}
		return nil, errors.New("upload failed")
	}
	if err := publish(context.Background(), run, "owner/repo", "Example", "1.0", file, true, 5); err == nil {
		t.Fatal("ignored upload failure")
	}
	if listCalls != 1 {
		t.Fatal("cleanup attempted after failure")
	}
}
func TestUnmanagedReleaseCollision(t *testing.T) {
	run := func(context.Context, []byte, ...string) ([]byte, error) {
		t.Fatal("modified unmanaged release")
		return nil, nil
	}
	if _, err := upsertRelease(context.Background(), run, "owner/repo", "v1.0", "title", true, []release{{ID: 1, Tag: "v1.0"}}); err == nil {
		t.Fatal("accepted collision")
	}
}
func TestCleanupFailures(t *testing.T) {
	for _, keep := range []int{-1, 5} {
		run := func(context.Context, []byte, ...string) ([]byte, error) { return nil, errors.New("API denied") }
		if err := cleanup(context.Background(), run, "owner/repo", keep, false); err == nil {
			t.Fatal("ignored failure")
		}
	}
	if err := runCleanup(context.Background(), []string{"--keep=0"}); err != nil {
		t.Fatal(err)
	}
}

func TestPublishingRunsCleanupAfterBothUploads(t *testing.T) {
	file := filepath.Join(t.TempDir(), "image")
	os.WriteFile(file, []byte("image"), 0600)
	var events []string
	run := func(_ context.Context, input []byte, args ...string) ([]byte, error) {
		if input != nil {
			var p map[string]any
			json.Unmarshal(input, &p)
			tag := p["tag_name"].(string)
			data, _ := json.Marshal(release{ID: 20, Tag: tag})
			return data, nil
		}
		if args[0] == "api" {
			events = append(events, "list")
			var rs []release
			for i := 1; i <= 7; i++ {
				rs = append(rs, release{ID: int64(i), Tag: fmt.Sprintf("v%d", i), Body: releaseMarker, Published: time.Unix(int64(i), 0)})
			}
			return releasesJSON(rs), nil
		}
		events = append(events, args[1]+":"+args[2])
		return nil, nil
	}
	if err := publish(context.Background(), run, "owner/repo", "App", "8", file, true, 5); err != nil {
		t.Fatal(err)
	}
	expected := []string{"list", "upload:v8", "upload:latest", "list", "delete:v2", "delete:v1"}
	if !reflect.DeepEqual(events, expected) {
		t.Fatalf("events %v", events)
	}
}

func TestCleanupStopsOnDeletionFailure(t *testing.T) {
	calls := 0
	run := func(_ context.Context, _ []byte, args ...string) ([]byte, error) {
		if args[0] == "api" {
			return releasesJSON([]release{{ID: 3, Tag: "v3", Body: releaseMarker}, {ID: 2, Tag: "v2", Body: releaseMarker}, {ID: 1, Tag: "v1", Body: releaseMarker}}), nil
		}
		calls++
		return nil, errors.New("delete denied")
	}
	if err := cleanup(context.Background(), run, "owner/repo", 1, false); err == nil {
		t.Fatal("ignored deletion failure")
	}
	if calls != 1 {
		t.Fatal("continued deletion after failure")
	}
}
