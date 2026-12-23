package gemini

import "testing"

func TestApplyNoHangSlot(t *testing.T) {
	tests := []struct {
		name     string
		signedIn bool
		mode     int
		want     bool
	}{
		{name: "neon signed in", signedIn: true, mode: 3, want: true},
		{name: "carbon signed in", signedIn: true, mode: 8, want: true},
		{name: "helium signed in", signedIn: true, mode: 1, want: true},
		{name: "auto signed in", signedIn: true, mode: 6, want: false},
		{name: "neon anonymous", signedIn: false, mode: 3, want: false},
		{name: "helium anonymous", signedIn: false, mode: 1, want: false},
		{name: "carbon anonymous", signedIn: false, mode: 8, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := applyNoHangSlot(tt.signedIn, tt.mode); got != tt.want {
				t.Errorf("applyNoHangSlot(%v, %d) = %v, want %v", tt.signedIn, tt.mode, got, tt.want)
			}
		})
	}
}
