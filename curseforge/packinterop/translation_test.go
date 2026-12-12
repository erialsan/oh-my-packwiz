package packinterop

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"

	"github.com/packwiz/packwiz/core"
)

func TestWriteManifestFromPackLoaders(t *testing.T) {
	t.Run("cleanroom", func(t *testing.T) {
		pack := core.Pack{
			Name:    "Test Cleanroom",
			Version: "1.0.0",
			Versions: map[string]string{
				"minecraft": "1.12.2",
				"cleanroom": "0.7.20-alpha",
			},
		}
		var buf bytes.Buffer
		err := WriteManifestFromPack(pack, nil, ManifestOptions{
			JavaVersion:    25,
			RecommendedRAM: 8192,
			Patches:        []string{"patches/org.lwjgl.json", "patches/net.minecraftforge.json"},
		}, &buf)
		if err != nil {
			t.Fatal(err)
		}

		var got cursePackMeta
		if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if len(got.Minecraft.ModLoaders) != 1 || got.Minecraft.ModLoaders[0].ID != "cleanroom-0.7.20-alpha" {
			t.Fatalf("unexpected modLoaders: %+v", got.Minecraft.ModLoaders)
		}
		if got.Minecraft.JavaVersion != 25 || got.Minecraft.RecommendedRAM != 8192 {
			t.Fatalf("unexpected java/ram: %d / %d", got.Minecraft.JavaVersion, got.Minecraft.RecommendedRAM)
		}
		if !slices.Equal(got.Minecraft.Patches, []string{"patches/org.lwjgl.json", "patches/net.minecraftforge.json"}) {
			t.Fatalf("unexpected patches: %v", got.Minecraft.Patches)
		}
	})

	t.Run("lwjgl3ify default and override forge version", func(t *testing.T) {
		pack := core.Pack{
			Name:    "Test LWJGL3ify",
			Version: "1.0.0",
			Versions: map[string]string{
				"minecraft": "1.7.10",
				"lwjgl3ify": "3.1.1",
			},
		}
		var buf bytes.Buffer
		if err := WriteManifestFromPack(pack, nil, ManifestOptions{JavaVersion: 25}, &buf); err != nil {
			t.Fatal(err)
		}
		var got cursePackMeta
		if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if len(got.Minecraft.ModLoaders) != 1 || got.Minecraft.ModLoaders[0].ID != "forge-"+DefaultLwjgl3ifyForgeVersion {
			t.Fatalf("expected default forge loader, got %+v", got.Minecraft.ModLoaders)
		}

		buf.Reset()
		if err := WriteManifestFromPack(pack, nil, ManifestOptions{ForgeVersion: "10.13.4.1614-custom"}, &buf); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.Minecraft.ModLoaders[0].ID != "forge-10.13.4.1614-custom" {
			t.Fatalf("expected overridden forge loader, got %+v", got.Minecraft.ModLoaders)
		}
	})
}
