package pageaudit

import (
	"testing"
)

func TestVirtualKeyCode(t *testing.T) {
	cases := map[string]int{
		"KeyA": 65, "KeyZ": 90, "Digit0": 48, "Digit9": 57,
		"Enter": 13, "Tab": 9, "Backspace": 8, "Escape": 27, "Space": 32,
		"ArrowLeft": 37, "ArrowDown": 40, "Numpad5": 101, "F1": 112, "F12": 123,
	}
	for code, want := range cases {
		if got := VirtualKeyCode(code); got != want {
			t.Fatalf("VirtualKeyCode(%s)=%d，应 %d", code, got, want)
		}
	}
	for _, code := range []string{"Unknown", "Key", "F25", "Digit"} {
		if got := VirtualKeyCode(code); got != 0 {
			t.Fatalf("VirtualKeyCode(%s) 应为 0，实得 %d", code, got)
		}
	}
}

func TestModifiersBitmask(t *testing.T) {
	if got := ModifiersBitmask([]string{"alt", "shift"}); got != 9 {
		t.Fatalf("alt+shift 应为 9，实得 %d", got)
	}
	if got := ModifiersBitmask([]string{"ctrl"}); got != 2 {
		t.Fatalf("ctrl 应为 2，实得 %d", got)
	}
	if got := ModifiersBitmask([]string{"Meta"}); got != 4 {
		t.Fatalf("meta 大小写不敏感应为 4，实得 %d", got)
	}
	if got := ModifiersBitmask(nil); got != 0 {
		t.Fatalf("空修饰应为 0，实得 %d", got)
	}
}
