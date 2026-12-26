package pack

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/store"
)

func TestNormalizeDouyinURL(t *testing.T) {
	valid := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"   ", ""},
		{"https://v.douyin.com/DXybEuGJYG0/", "https://v.douyin.com/DXybEuGJYG0/"},
		{"  https://www.douyin.com/user/MS4wLjABAAAA?from=share  ", "https://www.douyin.com/user/MS4wLjABAAAA?from=share"},
		{"https://m.douyin.com/share/user/x", "https://m.douyin.com/share/user/x"},
		{"https://www.iesdouyin.com/share/user/x", "https://www.iesdouyin.com/share/user/x"},
	}
	for _, tc := range valid {
		got, err := normalizeDouyinURL(tc.in)
		if err != nil || got != tc.want {
			t.Fatalf("normalizeDouyinURL(%q) = (%q, %v), want (%q, nil)", tc.in, got, err, tc.want)
		}
	}
	// 规范化后必定通过 displayDouyinURL，非法值降级为空串。
	if got := displayDouyinURL("https://v.douyin.com/DXybEuGJYG0/"); got != "https://v.douyin.com/DXybEuGJYG0/" {
		t.Fatalf("displayDouyinURL valid = %q", got)
	}
	if got := displayDouyinURL("javascript:alert(1)"); got != "" {
		t.Fatalf("displayDouyinURL invalid must degrade to empty, got %q", got)
	}

	invalid := []string{
		"http://v.douyin.com/DXybEuGJYG0/",
		"https://example.com/",
		"https://douyin.com.evil.cn/",
		"https://notdouyin.com/",
		"javascript:alert(1)",
		"file:///C:/Windows/System32/cmd.exe",
		"https://user:pass@v.douyin.com/x",
		"https://localhost/x",
		"https://v.douyin.com/a b",
		"v.douyin.com/DXybEuGJYG0/",
		"https://v.douyin.com/" + strings.Repeat("a", 2048),
		"https:///nohost",
	}
	for _, raw := range invalid {
		if got, err := normalizeDouyinURL(raw); !errors.Is(err, ErrInvalidMedia) || got != "" {
			t.Fatalf("normalizeDouyinURL(%q) = (%q, %v), want ErrInvalidMedia", raw, got, err)
		}
	}
}

func buildSingleManifestZip(t *testing.T, manifestJSON string) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("manifest.json")
	if err != nil {
		t.Fatalf("create manifest entry: %v", err)
	}
	if _, err := w.Write([]byte(manifestJSON)); err != nil {
		t.Fatalf("write manifest entry: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	zipPath := filepath.Join(t.TempDir(), "pack.zip")
	if err := os.WriteFile(zipPath, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write zip: %v", err)
	}
	return zipPath
}

func TestDouyinURLPackRoundTripValidationAndImport(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	loader := NewLoader(filepath.Join(root, "packs"), st)
	created, err := loader.CreatePack(ctx, protocol.CreatePackRequest{ID: "local-douyin", Name: "抖音链接测试包"})
	if err != nil {
		t.Fatalf("create pack: %v", err)
	}
	if created.DouyinURL != "" {
		t.Fatalf("expected blank douyinUrl on fresh pack, got %q", created.DouyinURL)
	}

	const link = "https://v.douyin.com/DXybEuGJYG0/"
	updated, err := loader.UpdatePack(ctx, "local-douyin", protocol.UpdatePackRequest{Name: created.Name, DouyinURL: link})
	if err != nil || updated.DouyinURL != link {
		t.Fatalf("update pack douyinUrl failed: %v %+v", err, updated)
	}
	active, err := loader.GetActivePackView(ctx)
	if err != nil || active.DouyinURL != link {
		t.Fatalf("active pack view missing douyinUrl: %v %+v", err, active)
	}
	listed, err := loader.ListPacks(ctx)
	if err != nil || len(listed.Items) != 1 || listed.Items[0].DouyinURL != link {
		t.Fatalf("listed pack missing douyinUrl: %v %+v", err, listed.Items)
	}
	manifest, _, err := loader.LoadManifest("local-douyin")
	if err != nil || manifest.DouyinURL != link {
		t.Fatalf("manifest douyinUrl not persisted: %v %+v", err, manifest)
	}

	// 非法链接拒绝写入且不覆盖既有值。
	if _, err := loader.UpdatePack(ctx, "local-douyin", protocol.UpdatePackRequest{Name: created.Name, DouyinURL: "javascript:alert(1)"}); !errors.Is(err, ErrInvalidMedia) {
		t.Fatalf("expected ErrInvalidMedia for unsafe douyinUrl, got %v", err)
	}
	manifest, _, err = loader.LoadManifest("local-douyin")
	if err != nil || manifest.DouyinURL != link {
		t.Fatalf("rejected update must not overwrite stored douyinUrl: %v %+v", err, manifest)
	}

	// ZIP 导入时非法 douyinUrl 拒绝整包，合法值随导入带出。
	badZip := buildSingleManifestZip(t, `{"id":"local-bad-link","name":"坏链接包","douyinUrl":"http://v.douyin.com/DXybEuGJYG0/"}`)
	if _, err := loader.ImportPackZip(ctx, badZip, "local-bad-link"); !errors.Is(err, ErrUnsafeArchive) {
		t.Fatalf("expected ErrUnsafeArchive importing bad douyinUrl, got %v", err)
	}
	goodZip := buildSingleManifestZip(t, `{"id":"local-good-link","name":"好链接包","douyinUrl":"https://v.douyin.com/DXybEuGJYG0/"}`)
	imported, err := loader.ImportPackZip(ctx, goodZip, "local-good-link")
	if err != nil || imported.DouyinURL != link {
		t.Fatalf("expected imported douyinUrl round trip, got %v %+v", err, imported)
	}

	// 清空链接恢复空串。
	cleared, err := loader.UpdatePack(ctx, "local-douyin", protocol.UpdatePackRequest{Name: created.Name, DouyinURL: "   "})
	if err != nil || cleared.DouyinURL != "" {
		t.Fatalf("expected cleared douyinUrl to be empty, got %v %+v", err, cleared)
	}
}
