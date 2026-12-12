package curseforge

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/packwiz/packwiz/core"
)

type loaderPatchResult struct {
	JavaVersion int
	Patches     []string
}

type loaderPatchSource struct {
	repo        string
	directURL   func(version string) string
	matchAsset  func(name string) bool
	missingHint string
}

var loaderPatchSources = map[string]loaderPatchSource{
	"lwjgl3ify": {
		repo: "GTNewHorizons/lwjgl3ify",
		directURL: func(v string) string {
			return fmt.Sprintf("https://github.com/GTNewHorizons/lwjgl3ify/releases/download/%s/lwjgl3ify-%s-curse.zip", v, v)
		},
		matchAsset:  func(name string) bool { return strings.HasSuffix(name, "-curse.zip") },
		missingHint: "lwjgl3ify -curse.zip assets are published starting from version 3.0.39",
	},
	"cleanroom": {
		repo: "CleanroomMC/Cleanroom",
		directURL: func(v string) string {
			return fmt.Sprintf("https://github.com/CleanroomMC/Cleanroom/releases/download/%s/cleanroom-%s.zip", v, v)
		},
		matchAsset:  func(name string) bool { return strings.HasSuffix(name, ".zip") },
		missingHint: "no Cleanroom .zip release asset found for this version",
	},
}

func applyLoaderPatch(pack core.Pack, index *core.Index, exp *zip.Writer) (loaderPatchResult, error) {
	for _, loader := range []string{"lwjgl3ify", "cleanroom"} {
		version, ok := pack.Versions[loader]
		if !ok {
			continue
		}
		fmt.Printf("Applying %s %s patch...\n", core.ComponentToFriendlyName(loader), version)
		zipPath, err := fetchLoaderPatchZip(loader, version)
		if err != nil {
			return loaderPatchResult{}, err
		}
		return applyLoaderPatchZip(loader, zipPath, index, exp)
	}
	return loaderPatchResult{}, nil
}

func fetchLoaderPatchZip(loader, version string) (string, error) {
	src, ok := loaderPatchSources[loader]
	if !ok {
		return "", fmt.Errorf("unsupported patch loader: %s", loader)
	}
	if version == "" || strings.ContainsAny(version, `/\`) || strings.Contains(version, "..") {
		return "", fmt.Errorf("invalid %s version: %q", loader, version)
	}

	cacheRoot, err := core.GetPackwizCache()
	if err != nil {
		return "", fmt.Errorf("failed to locate packwiz cache: %w", err)
	}
	patchDir := filepath.Join(cacheRoot, "loader-patches")
	if err := os.MkdirAll(patchDir, 0755); err != nil {
		return "", fmt.Errorf("failed to create loader patch cache directory: %w", err)
	}
	cachePath := filepath.Join(patchDir, fmt.Sprintf("%s-%s.zip", loader, version))
	if info, err := os.Stat(cachePath); err == nil && info.Size() > 0 {
		return cachePath, nil
	}

	downloadURL := src.directURL(version)
	resp, err := core.GetWithUA(downloadURL, "application/octet-stream")
	if err != nil {
		return "", fmt.Errorf("failed to download %s patch: %w", loader, err)
	}
	if resp.StatusCode == http.StatusNotFound {
		_ = resp.Body.Close()
		fallbackURL, err := lookupReleaseAssetURL(src, version)
		if err != nil {
			return "", fmt.Errorf("failed to find %s %s patch (%s): %w", loader, version, src.missingHint, err)
		}
		resp, err = core.GetWithUA(fallbackURL, "application/octet-stream")
		if err != nil {
			return "", fmt.Errorf("failed to download %s patch from %s: %w", loader, fallbackURL, err)
		}
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("failed to download %s %s patch: HTTP %d", loader, version, resp.StatusCode)
	}

	tmp, err := os.CreateTemp(patchDir, loader+"-*.tmp")
	if err != nil {
		return "", fmt.Errorf("failed to create temp file for %s patch: %w", loader, err)
	}
	tmpPath := tmp.Name()
	if _, err := io.Copy(tmp, resp.Body); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("failed to save %s patch: %w", loader, err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("failed to close %s patch temp file: %w", loader, err)
	}
	if err := os.Rename(tmpPath, cachePath); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("failed to cache %s patch: %w", loader, err)
	}
	return cachePath, nil
}

func lookupReleaseAssetURL(src loaderPatchSource, version string) (string, error) {
	apiURL := fmt.Sprintf("https://api.github.com/repos/%s/releases/tags/%s", src.repo, version)
	resp, err := core.GetWithUA(apiURL, "application/vnd.github+json")
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GitHub API returned HTTP %d", resp.StatusCode)
	}
	var release struct {
		Assets []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&release); err != nil {
		return "", err
	}
	for _, a := range release.Assets {
		if src.matchAsset(a.Name) {
			return a.BrowserDownloadURL, nil
		}
	}
	return "", fmt.Errorf("no matching release asset in %s@%s", src.repo, version)
}

func applyLoaderPatchZip(loader, zipPath string, index *core.Index, exp *zip.Writer) (loaderPatchResult, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return loaderPatchResult{}, fmt.Errorf("failed to open %s patch zip: %w", loader, err)
	}
	defer func() { _ = zr.Close() }()

	switch loader {
	case "lwjgl3ify":
		return applyLwjgl3ifyZip(zr.File, index, exp)
	case "cleanroom":
		return applyCleanroomZip(zr.File, index, exp)
	default:
		return loaderPatchResult{}, fmt.Errorf("unsupported patch loader: %s", loader)
	}
}

func applyLwjgl3ifyZip(files []*zip.File, index *core.Index, exp *zip.Writer) (loaderPatchResult, error) {
	var res loaderPatchResult
	for _, f := range files {
		if f.FileInfo().IsDir() {
			continue
		}
		clean, ok := cleanZipEntry(f.Name)
		if !ok {
			continue
		}
		if clean == "manifest-additions.json" {
			// shortcut: only reads minecraft.javaVersion and minecraft.patches; switch to generic JSON merge if lwjgl3ify adds other fields
			var additions struct {
				Minecraft struct {
					JavaVersion int      `json:"javaVersion"`
					Patches     []string `json:"patches"`
				} `json:"minecraft"`
			}
			if err := readZipJSON(f, &additions); err != nil {
				return loaderPatchResult{}, fmt.Errorf("failed to parse manifest-additions.json: %w", err)
			}
			res.JavaVersion = additions.Minecraft.JavaVersion
			res.Patches = additions.Minecraft.Patches
			continue
		}
		rel, ok := strings.CutPrefix(clean, "overrides/")
		if !ok {
			continue
		}
		if !strings.HasPrefix(rel, "patches/") && !strings.HasPrefix(rel, "libraries/") {
			continue
		}
		if err := copyPatchOverride(f, rel, index, exp); err != nil {
			return loaderPatchResult{}, err
		}
	}
	return res, nil
}

func applyCleanroomZip(files []*zip.File, index *core.Index, exp *zip.Writer) (loaderPatchResult, error) {
	var res loaderPatchResult
	var middlePatches []string
	var hasLwjgl, hasForge bool

	for _, f := range files {
		if f.FileInfo().IsDir() {
			continue
		}
		clean, ok := cleanZipEntry(f.Name)
		if !ok {
			continue
		}
		if !strings.HasPrefix(clean, "patches/") && !strings.HasPrefix(clean, "libraries/") {
			continue
		}
		if strings.HasPrefix(clean, "patches/") && strings.HasSuffix(clean, ".json") {
			switch clean {
			case "patches/org.lwjgl.json":
				hasLwjgl = true
			case "patches/net.minecraftforge.json":
				hasForge = true
				var forgePatch struct {
					CompatibleJavaMajors []int `json:"compatibleJavaMajors"`
				}
				if err := readZipJSON(f, &forgePatch); err != nil {
					return loaderPatchResult{}, fmt.Errorf("failed to parse %s: %w", clean, err)
				}
				if len(forgePatch.CompatibleJavaMajors) > 0 {
					res.JavaVersion = forgePatch.CompatibleJavaMajors[0]
				}
			default:
				middlePatches = append(middlePatches, clean)
			}
		}
		if err := copyPatchOverride(f, clean, index, exp); err != nil {
			return loaderPatchResult{}, err
		}
	}

	// Order matches mmc-pack.json: org.lwjgl before net.minecraftforge
	sort.Strings(middlePatches)
	if hasLwjgl {
		res.Patches = append(res.Patches, "patches/org.lwjgl.json")
	}
	res.Patches = append(res.Patches, middlePatches...)
	if hasForge {
		res.Patches = append(res.Patches, "patches/net.minecraftforge.json")
	}
	return res, nil
}

func cleanZipEntry(name string) (string, bool) {
	p := strings.TrimLeft(strings.ReplaceAll(name, "\\", "/"), "/")
	if p == "" {
		return "", false
	}
	c := path.Clean(p)
	if c == "." || c == ".." || strings.HasPrefix(c, "../") {
		return "", false
	}
	return c, true
}

func readZipJSON(f *zip.File, dst any) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()
	return json.NewDecoder(rc).Decode(dst)
}

func copyPatchOverride(f *zip.File, relPath string, index *core.Index, exp *zip.Writer) error {
	if existing, ok := index.Files[relPath]; ok && !existing.IsMetaFile() {
		// Local pack override takes precedence and avoids duplicate zip entries
		return nil
	}
	rc, err := f.Open()
	if err != nil {
		return fmt.Errorf("failed to read %s from patch zip: %w", f.Name, err)
	}
	defer func() { _ = rc.Close() }()

	w, err := exp.Create(path.Join("overrides", relPath))
	if err != nil {
		return fmt.Errorf("failed to write overrides/%s: %w", relPath, err)
	}
	if _, err := io.Copy(w, rc); err != nil {
		return fmt.Errorf("failed to copy overrides/%s: %w", relPath, err)
	}
	return nil
}
