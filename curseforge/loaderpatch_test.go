package curseforge

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/BurntSushi/toml"
	"github.com/jarcoal/httpmock"
	"github.com/packwiz/packwiz/core"
	"github.com/spf13/viper"
)

func createTestZip(t *testing.T, entries map[string]string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "patch.zip")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, content := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestApplyLwjgl3ifyZip(t *testing.T) {
	patchZip := createTestZip(t, map[string]string{
		"manifest-additions.json": `{
			"minecraft": {
				"javaVersion": 25,
				"patches": ["patches/org.lwjgl3.json", "patches/net.minecraftforge.json"]
			}
		}`,
		"overrides/patches/org.lwjgl3.json":          `{"name":"lwjgl3"}`,
		"overrides/patches/net.minecraftforge.json":  `{"-libraries":[]}`,
		"overrides/libraries/forgePatches.jar":       "jarbytes",
		"overrides/mods/should-not-be-copied.jar":    "ignored",
		"../escape.txt":                              "bad",
	})

	indexPath := filepath.Join(t.TempDir(), "index.toml")
	if err := os.WriteFile(indexPath, []byte("hash-format = \"sha256\"\n[[files]]\nfile = \"patches/net.minecraftforge.json\"\nhash = \"abc\"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	index, err := core.LoadIndex(indexPath)
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	res, err := applyLoaderPatchZip("lwjgl3ify", patchZip, &index, zw)
	if err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	if res.JavaVersion != 25 {
		t.Fatalf("expected JavaVersion 25, got %d", res.JavaVersion)
	}
	if !slices.Equal(res.Patches, []string{"patches/org.lwjgl3.json", "patches/net.minecraftforge.json"}) {
		t.Fatalf("unexpected patches: %v", res.Patches)
	}

	zr, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	slices.Sort(names)
	want := []string{"overrides/libraries/forgePatches.jar", "overrides/patches/org.lwjgl3.json"}
	if !slices.Equal(names, want) {
		t.Fatalf("expected zip entries %v, got %v", want, names)
	}
}

func TestApplyCleanroomZip(t *testing.T) {
	patchZip := createTestZip(t, map[string]string{
		"instance.cfg":                "InstanceType=OneSix\n",
		"mmc-pack.json":               `{"formatVersion":1}`,
		"patches/net.minecraftforge.json": `{"compatibleJavaMajors":[25]}`,
		"patches/org.lwjgl.json":          `{"name":"lwjgl"}`,
		"libraries/lwjgl-empty.jar":       "empty",
	})

	index := core.Index{Files: core.IndexFiles{}}
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	res, err := applyLoaderPatchZip("cleanroom", patchZip, &index, zw)
	if err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	if res.JavaVersion != 25 {
		t.Fatalf("expected JavaVersion 25, got %d", res.JavaVersion)
	}
	wantPatches := []string{"patches/org.lwjgl.json", "patches/net.minecraftforge.json"}
	if !slices.Equal(res.Patches, wantPatches) {
		t.Fatalf("expected patches %v, got %v", wantPatches, res.Patches)
	}

	zr, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	slices.Sort(names)
	wantEntries := []string{
		"overrides/libraries/lwjgl-empty.jar",
		"overrides/patches/net.minecraftforge.json",
		"overrides/patches/org.lwjgl.json",
	}
	if !slices.Equal(names, wantEntries) {
		t.Fatalf("expected zip entries %v, got %v", wantEntries, names)
	}
}

func TestFetchLoaderPatchZipCacheAndFallback(t *testing.T) {
	httpmock.Activate(t)
	cacheDir := t.TempDir()
	viper.Set("cache.directory", cacheDir)
	t.Cleanup(func() { viper.Set("cache.directory", "") })

	directURL := "https://github.com/CleanroomMC/Cleanroom/releases/download/0.7.20-alpha/cleanroom-0.7.20-alpha.zip"
	apiURL := "https://api.github.com/repos/CleanroomMC/Cleanroom/releases/tags/0.7.20-alpha"
	fallbackURL := "https://github.com/CleanroomMC/Cleanroom/releases/download/0.7.20-alpha/Cleanroom-MMC.zip"

	httpmock.RegisterResponder("GET", directURL, httpmock.NewStringResponder(404, "not found"))
	httpmock.RegisterResponder("GET", apiURL, httpmock.NewStringResponder(200,
		`{"assets":[{"name":"Cleanroom-MMC.zip","browser_download_url":"`+fallbackURL+`"}]}`))
	httpmock.RegisterResponder("GET", fallbackURL, httpmock.NewBytesResponder(200, []byte("zipdata")))

	p1, err := fetchLoaderPatchZip("cleanroom", "0.7.20-alpha")
	if err != nil {
		t.Fatal(err)
	}
	// Second call must hit cache without making new HTTP requests
	p2, err := fetchLoaderPatchZip("cleanroom", "0.7.20-alpha")
	if err != nil {
		t.Fatal(err)
	}
	if p1 != p2 {
		t.Fatalf("expected same cached path, got %s vs %s", p1, p2)
	}
	if httpmock.GetTotalCallCount() != 3 {
		t.Fatalf("expected 3 HTTP calls (direct 404 + api + fallback), got %d", httpmock.GetTotalCallCount())
	}
}

func TestParseExportDataFromTOML(t *testing.T) {
	var pack core.Pack
	_, err := toml.Decode(`
[export.curseforge]
project-id = 12345
forge-version = "10.13.4.1614"
java-version = 25
recommended-ram = 8192
`, &pack)
	if err != nil {
		t.Fatal(err)
	}
	got, err := parseExportData(pack.Export["curseforge"])
	if err != nil {
		t.Fatal(err)
	}
	if got.ProjectID != 12345 || got.ForgeVersion != "10.13.4.1614" || got.JavaVersion != 25 || got.RecommendedRAM != 8192 {
		t.Fatalf("unexpected export data: %+v", got)
	}
}
