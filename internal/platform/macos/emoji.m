// Draws colour emoji with CoreText.
//
// Apple Color Emoji stores its glyphs as bitmaps, which Go's font packages cannot read,
// and the emoji people actually type are often sequences — a skin tone, a ZWJ family, a
// flag — that only the font's own substitution rules turn into one picture. CoreText does
// both, exactly as every other macOS app draws them.
#import <CoreText/CoreText.h>
#import <CoreGraphics/CoreGraphics.h>
#include <math.h>
#include <string.h>
#include "bridge.h"

bool rc_draw_emoji(const char *utf8, int w, int h, uint8_t *rgba) {
	memset(rgba, 0, (size_t)w * h * 4);
	CFStringRef text = CFStringCreateWithCString(NULL, utf8, kCFStringEncodingUTF8);
	if (!text) return false;

	// Measure at a reference size, then redraw at the size that fills the box.
	const CGFloat ref = 100;
	CTFontRef refFont = CTFontCreateWithName(CFSTR("AppleColorEmoji"), ref, NULL);
	CFStringRef keys[] = {kCTFontAttributeName};
	CFTypeRef vals[] = {refFont};
	CFDictionaryRef attrs = CFDictionaryCreate(NULL, (const void **)keys, (const void **)vals, 1,
		&kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	CFAttributedStringRef as = CFAttributedStringCreate(NULL, text, attrs);
	CTLineRef line = CTLineCreateWithAttributedString(as);
	CFRelease(as);
	CFRelease(attrs);

	// Only draw what the emoji font itself covers: a sequence it does not know would
	// fall back to other fonts and come out as text.
	bool emoji = true;
	CFArrayRef runs = CTLineGetGlyphRuns(line); // owned by line
	CFIndex nRuns = CFArrayGetCount(runs);
	for (CFIndex i = 0; i < nRuns; i++) {
		CTRunRef run = CFArrayGetValueAtIndex(runs, i);
		CTFontRef f = CFDictionaryGetValue(CTRunGetAttributes(run), kCTFontAttributeName);
		CFStringRef name = f ? CTFontCopyPostScriptName(f) : NULL;
		if (!name || !CFEqual(name, CFSTR("AppleColorEmoji"))) emoji = false;
		if (name) CFRelease(name);
	}
	// The drawn picture's own bounds, not the font's line box, which has room above and
	// below: terminals scale an emoji to fill its cells.
	CGRect ink = CTLineGetBoundsWithOptions(line, kCTLineBoundsUseGlyphPathBounds);
	CFRelease(line);
	CFRelease(refFont);
	if (!emoji || nRuns == 0 || ink.size.width <= 0 || ink.size.height <= 0) {
		CFRelease(text);
		return false;
	}

	// Fit the picture inside w×h with a little air, centred.
	const CGFloat fill = 0.92;
	CGFloat k = fmin(w / ink.size.width, h / ink.size.height) * fill;
	CGFloat size = ref * k;
	CTFontRef font = CTFontCreateWithName(CFSTR("AppleColorEmoji"), size, NULL);
	vals[0] = font;
	attrs = CFDictionaryCreate(NULL, (const void **)keys, (const void **)vals, 1,
		&kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	as = CFAttributedStringCreate(NULL, text, attrs);
	line = CTLineCreateWithAttributedString(as);
	CFRelease(as);
	CFRelease(attrs);
	CFRelease(text);
	ink = CTLineGetBoundsWithOptions(line, kCTLineBoundsUseGlyphPathBounds);

	CGColorSpaceRef cs = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
	CGContextRef ctx = CGBitmapContextCreate(rgba, w, h, 8, (size_t)w * 4, cs,
		kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big);
	CGColorSpaceRelease(cs);
	if (!ctx) {
		CFRelease(line);
		CFRelease(font);
		return false;
	}
	// CoreGraphics counts y up from the bottom; the buffer's first row is the top.
	CGContextSetTextPosition(ctx, (w - ink.size.width) / 2 - ink.origin.x,
		(h - ink.size.height) / 2 - ink.origin.y);
	CTLineDraw(line, ctx);
	CGContextRelease(ctx);
	CFRelease(line);
	CFRelease(font);
	return true;
}
