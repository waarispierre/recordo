package macos

/*
#include <stdlib.h>
#include "bridge.h"
*/
import "C"

import (
	"image"
	"unsafe"
)

// Emoji draws an emoji grapheme — one emoji or a sequence such as 👍🏽 — in Apple Color
// Emoji, fitted and centred in a w×h image. ok is false when the emoji font cannot draw
// it as a single picture. Safe to call from any goroutine.
func Emoji(text string, w, h int) (img *image.RGBA, ok bool) {
	if w <= 0 || h <= 0 || text == "" {
		return nil, false
	}
	img = image.NewRGBA(image.Rect(0, 0, w, h))
	cs := C.CString(text)
	defer C.free(unsafe.Pointer(cs))
	if !C.rc_draw_emoji(cs, C.int(w), C.int(h), (*C.uint8_t)(unsafe.Pointer(&img.Pix[0]))) {
		return nil, false
	}
	return img, true
}
