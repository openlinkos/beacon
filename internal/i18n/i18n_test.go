package i18n

import (
	"testing"
)

func withCatalogue(t *testing.T, m map[string]string) {
	t.Helper()
	old := zh
	zh = m
	t.Cleanup(func() { zh = old })
}

func TestRender(t *testing.T) {
	withCatalogue(t, map[string]string{
		"entrance %s":                "入口 %s",
		"%s: must be at least %d":    "%s：至少要 %d",
		"reload failed: %w":          "重新加载失败：%w",
		"%[1]s is used by %[2]s":     "%[2]s 用到了 %[1]s",
		"configuration errors (%d):": "配置有 %d 处错误：",
	})
	if got := T(ZH, "%[1]s is used by %[2]s", "a", "b"); got != "b 用到了 a" {
		t.Errorf("indexed = %q", got)
	}
	if got := T(ZH, "untranslated %d", 3); got != "untranslated 3" {
		t.Errorf("fallback = %q", got)
	}
}

func TestMessage(t *testing.T) {
	if got := T(EN, "100%% done"); got != "100% done" {
		t.Errorf("percent = %q", got)
	}
	if ZH.HTML() != "zh-CN" || EN.HTML() != "en" || EN.Name() != "English" {
		t.Error("HTML or Name")
	}
}
