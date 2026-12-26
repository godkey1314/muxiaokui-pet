//go:build windows

package desktopshell

import (
	"strings"
	"testing"
)

func TestPetStageLayoutEffectiveDimensionsAndClampedReconcile(t *testing.T) {
	layout := newPetStageLayout(460, 620)
	if layout.effectiveBaseLogicalW() != 460 || layout.effectiveBaseLogicalH() != 620 {
		t.Fatalf("unexpected initial base dimensions: %dx%d", layout.effectiveBaseLogicalW(), layout.effectiveBaseLogicalH())
	}
	if layout.effectiveDesiredBaseLogicalW() != 460 || layout.effectiveDesiredBaseLogicalH() != 620 {
		t.Fatalf("unexpected initial desired dimensions: %dx%d", layout.effectiveDesiredBaseLogicalW(), layout.effectiveDesiredBaseLogicalH())
	}

	// Clamped monitor size reconciles base logical dimensions without overflowing min/max bounds.
	rec := layout.reconcileDpiClamped(600, 840, 460, 620, 1.5) // 400x560 logical
	if rec.BaseLogicalW != 400 || rec.BaseLogicalH != 560 {
		t.Fatalf("expected 400x560 clamped base logical dimensions, got %+v", rec)
	}
	if layout.effectiveBaseLogicalW() != 400 || layout.effectiveBaseLogicalH() != 560 {
		t.Fatalf("expected layout to preserve clamped 400x560, got %dx%d", layout.effectiveBaseLogicalW(), layout.effectiveBaseLogicalH())
	}
}

func TestPetStageLayoutTickDpiSync(t *testing.T) {
	layout := newPetStageLayout(460, 620)
	if layout.tickDpiSync(1.0, false) {
		t.Fatal("cold init must not trigger sync")
	}
	if !layout.tickDpiSync(1.5, true) {
		t.Fatal("scale change mid-drag must trigger immediate sync")
	}
	if layout.dpiSyncTicks != 15 {
		t.Fatalf("expected 15 pending ticks armed, got %d", layout.dpiSyncTicks)
	}
	// While dragging with steady scale, countdown remains frozen.
	if layout.tickDpiSync(1.5, true) || layout.dpiSyncTicks != 15 {
		t.Fatalf("dragging steady scale must freeze ticks at 15, got %d", layout.dpiSyncTicks)
	}
	// After release, ticks fire at 10, 4, and 0.
	fired := []int{}
	for i := 0; i < 15; i++ {
		if layout.tickDpiSync(1.5, false) {
			fired = append(fired, layout.dpiSyncTicks)
		}
	}
	if len(fired) != 3 || fired[0] != 10 || fired[1] != 4 || fired[2] != 0 {
		t.Fatalf("unexpected settle sync ticks: %v", fired)
	}
}

func TestBuildPanelInitScriptIsolation(t *testing.T) {
	script := buildPanelInitScript()
	if strings.Contains(strings.ToLower(script), "studio") || strings.Contains(script, "open-player") {
		t.Fatalf("panel init script must maintain zero studio residue: %s", script)
	}
	if !strings.Contains(script, `role: "panel"`) || !strings.Contains(script, `mode: "pet"`) {
		t.Fatalf("panel init script missing panel role metadata: %s", script)
	}
}
