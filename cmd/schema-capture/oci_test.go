package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func TestParseImageRefRequiresADigest(t *testing.T) {
	good := "ghcr.io/oddparts/unifi-os-server@sha256:" + string(bytes.Repeat([]byte("a"), 64))
	ref, err := parseImageRef(good)
	if err != nil || ref.registry != "ghcr.io" || ref.repository != "oddparts/unifi-os-server" {
		t.Fatalf("parseImageRef(%q) = %+v, %v", good, ref, err)
	}
	for _, bad := range []string{
		"ghcr.io/oddparts/unifi-os-server:11.0.104-uos6.0.21",
		"ghcr.io/oddparts/unifi-os-server:11.0.104-uos6.0.21@sha256:" + string(bytes.Repeat([]byte("a"), 64)),
		"oddparts/unifi-os-server@sha256:" + string(bytes.Repeat([]byte("a"), 64)),
		"ghcr.io/oddparts/unifi-os-server@sha256:short",
	} {
		if _, err := parseImageRef(bad); err == nil {
			t.Errorf("parseImageRef(%q) accepted a reference that does not pin bytes", bad)
		}
	}
}

func TestLayerHasMember(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, name := range []string{"usr/lib/unifi/lib/other.jar", "usr/lib/unifi/lib/ace.jar"} {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: 1, Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		tw.Write([]byte("x")) //nolint:errcheck
	}
	tw.Close()
	gz.Close()
	file := filepath.Join(t.TempDir(), "layer")
	if err := os.WriteFile(file, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if has, err := layerHasMember(file, ociLayerGzip, aceJarMember); err != nil || !has {
		t.Fatalf("layerHasMember = %v, %v; want true", has, err)
	}
	if has, err := layerHasMember(file, ociLayerGzip, "usr/lib/unifi/lib/missing.jar"); err != nil || has {
		t.Fatalf("layerHasMember for an absent member = %v, %v; want false", has, err)
	}
}
