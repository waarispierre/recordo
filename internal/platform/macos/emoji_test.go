package macos

import "testing"

func TestEmoji(t *testing.T) {
	// A skin-tone sequence comes out as one coloured picture.
	img, ok := Emoji("👍🏽", 56, 28)
	if !ok {
		t.Fatal("👍🏽 was not drawn")
	}
	coloured := false
	for i := 0; i < len(img.Pix); i += 4 {
		r, g, b, a := img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3]
		if a > 200 && (int(r)-int(b) > 60 || int(b)-int(r) > 60 || int(g)-int(b) > 60) {
			coloured = true
			break
		}
	}
	if !coloured {
		t.Error("the emoji has no colour")
	}
	// Text the emoji font does not draw as a picture is refused, so it falls back to text.
	for _, s := range []string{"a", "世", "✓", ""} {
		if _, ok := Emoji(s, 56, 28); ok {
			t.Errorf("%q drew as an emoji", s)
		}
	}
}
