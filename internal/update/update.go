package update

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/bestruirui/octopus/internal/client"
	"github.com/bestruirui/octopus/internal/conf"
	"github.com/bestruirui/octopus/internal/utils/log"
)

const (
	releasesAPI   = "https://api.github.com/repos/" + conf.Repository + "/releases"
	maxArchive    = 160 << 20
	maxExecutable = 256 << 20
)

var (
	githubPAT = os.Getenv(strings.ToUpper(conf.APP_NAME) + "_GITHUB_PAT")
	plusTag   = regexp.MustCompile(`^v([0-9]{1,9})\.([0-9]{1,9})\.([0-9]{1,9})-plus\.([0-9]{1,9})$`)
)

type LatestInfo struct {
	TagName         string `json:"tag_name"`
	PublishedAt     string `json:"published_at"`
	Body            string `json:"body"`
	Message         string `json:"message"`
	UpdateAvailable bool   `json:"update_available"`
}

type releaseAsset struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Digest string `json:"digest"`
	Size   int64  `json:"size"`
}

type release struct {
	LatestInfo
	Prerelease bool           `json:"prerelease"`
	Draft      bool           `json:"draft"`
	Assets     []releaseAsset `json:"assets"`
}

// Compare upstream version components and then the fork's own build counter.
func newer(current, tag string) bool {
	next := plusTag.FindStringSubmatch(tag)
	if next == nil {
		return false
	}
	prev := plusTag.FindStringSubmatch(current)
	if prev == nil {
		return true
	}
	for i := 1; i < len(next); i++ {
		a, _ := strconv.Atoi(next[i])
		b, _ := strconv.Atoi(prev[i])
		if a != b {
			return a > b
		}
	}
	return false
}

func request(path, accept string, limit int64, proxy bool) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	hc, err := client.GetHTTPClientSystemProxy(proxy)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, releasesAPI+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	if githubPAT != "" {
		req.Header.Set("Authorization", "Bearer "+githubPAT)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub release request returned HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("GitHub release response exceeds size limit")
	}
	return data, err
}

func fetch(path, accept string, limit int64) ([]byte, error) {
	data, err := request(path, accept, limit, false)
	if err == nil {
		return data, nil
	}
	log.Debugf("direct release request failed, trying proxy")
	if data, proxyErr := request(path, accept, limit, true); proxyErr == nil {
		return data, nil
	}
	return nil, err
}

func latestRelease() (*release, error) {
	body, err := fetch("/latest", "application/vnd.github+json", 4<<20)
	if err != nil {
		return nil, err
	}
	var r release
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	if r.Draft || r.Prerelease || !plusTag.MatchString(r.TagName) {
		return nil, fmt.Errorf("invalid Octopus Plus release")
	}
	r.UpdateAvailable = newer(conf.Version, r.TagName)
	return &r, nil
}

func GetLatestInfo() (*LatestInfo, error) {
	r, err := latestRelease()
	if err != nil {
		return nil, err
	}
	return &r.LatestInfo, nil
}

func (r *release) download(filename string) ([]byte, error) {
	for _, a := range r.Assets {
		if a.Name != filename {
			continue
		}
		if a.ID <= 0 || a.Size <= 0 || a.Size > maxArchive || !strings.HasPrefix(a.Digest, "sha256:") {
			return nil, fmt.Errorf("missing or invalid release asset metadata")
		}
		// Bind the download to this exact release even if latest changes in between.
		data, err := fetch("/assets/"+strconv.FormatInt(a.ID, 10), "application/octet-stream", a.Size)
		if err != nil {
			return nil, err
		}
		if err := a.verify(data); err != nil {
			return nil, err
		}
		return data, nil
	}
	return nil, fmt.Errorf("release %s does not contain %s", r.TagName, filename)
}

func (a releaseAsset) verify(data []byte) error {
	if int64(len(data)) != a.Size || fmt.Sprintf("sha256:%x", sha256.Sum256(data)) != a.Digest {
		return fmt.Errorf("release archive size or SHA-256 mismatch")
	}
	return nil
}

// Stage only the expected executable beside the live binary. Never extract
// release documentation over files in the installation directory.
func installArchive(data []byte, execPath, entry string) error {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	var exe *zip.File
	for _, f := range z.File {
		if f.Name != entry {
			continue
		}
		if exe != nil || !f.Mode().IsRegular() || f.UncompressedSize64 == 0 || f.UncompressedSize64 > maxExecutable {
			return fmt.Errorf("invalid executable in release archive")
		}
		exe = f
	}
	if exe == nil {
		return fmt.Errorf("release archive is missing %s", entry)
	}
	in, err := exe.Open()
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(execPath), ".octopus-update-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	n, err := io.Copy(tmp, io.LimitReader(in, maxExecutable+1))
	if err != nil {
		return err
	}
	if n != int64(exe.UncompressedSize64) {
		return fmt.Errorf("invalid executable length")
	}
	if err := tmp.Chmod(0755); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), execPath)
}
