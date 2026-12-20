package gemini

import "testing"

func TestApplyNoHangSlot(t *testing.T) {
	tests := []struct {
		name          string
		extra         map[int]any
		signedIn      bool
		mode          int
		want          any
		wantSet       bool
		wantTemporary bool
	}{
		{name: "neon signed in", extra: map[int]any{}, signedIn: true, mode: 3, want: 0, wantSet: true, wantTemporary: true},
		{name: "carbon signed in", extra: map[int]any{}, signedIn: true, mode: 8, want: 0, wantSet: true, wantTemporary: true},
		{name: "helium signed in", extra: map[int]any{}, signedIn: true, mode: 1, wantSet: false, wantTemporary: false},
		{name: "auto signed in", extra: map[int]any{}, signedIn: true, mode: 6, wantSet: false, wantTemporary: false},
		{name: "neon anonymous", extra: map[int]any{}, signedIn: false, mode: 3, wantSet: false, wantTemporary: false},
		{name: "explicit slot wins", extra: map[int]any{49: 40}, signedIn: true, mode: 3, want: 40, wantSet: true, wantTemporary: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotTemporary := applyNoHangSlot(tt.extra, tt.signedIn, tt.mode)
			if gotTemporary != tt.wantTemporary {
				t.Errorf("temporary = %v, want %v", gotTemporary, tt.wantTemporary)
			}
			got, ok := tt.extra[49]
			if ok != tt.wantSet {
				t.Fatalf("slot 49 set = %v, want %v (value %v)", ok, tt.wantSet, got)
			}
			if ok && got != tt.want {
				t.Errorf("slot 49 = %v, want %v", got, tt.want)
			}
		})
	}
}
