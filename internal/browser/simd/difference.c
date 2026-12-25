// Compare two packed I420 frames. The caller owns both buffers above
// __heap_base. Strides are multiples of four, including the chroma planes.
// Rebuild the embedded module with go generate ./internal/browser.
#include <wasm_simd128.h>

typedef unsigned u32;
static u32 bounds[4];

static inline int same32(const u32 *a, const u32 *b) {
    v128_t lo = wasm_v128_xor(wasm_v128_load(a), wasm_v128_load(b));
    v128_t hi = wasm_v128_xor(wasm_v128_load(a + 4), wasm_v128_load(b + 4));
    return !wasm_v128_any_true(wasm_v128_or(lo, hi));
}

// Return zero for a full frame, otherwise the address of [left, top, right, bottom].
// An empty difference has right == 0. Coordinates are in luma pixels.
const u32 *difference(const u32 *a, const u32 *b, u32 width, u32 height, u32 limit) {
    u32 left = width, top = height, right = 0, bottom = 0;
    for (u32 plane = 0; plane < 3; ++plane) {
        u32 scale = plane ? 2 : 1;
        u32 words = ((width + 7) / 8) * 2 / scale;
        for (u32 y = 0; y < height; y += scale, a += words, b += words) {
            u32 i = 0, j = words;
            while (i + 8 <= words && same32(a + i, b + i)) i += 8;
            while (i < words && a[i] == b[i]) ++i;
            if (i == words) continue;
            while (j >= i + 8 && same32(a + j - 8, b + j - 8)) j -= 8;
            while (a[j - 1] == b[j - 1]) --j;
            if (i * 4 * scale < left) left = i * 4 * scale;
            if (j * 4 * scale > right) right = j * 4 * scale;
            if (y < top) top = y;
            if (y + scale > bottom) bottom = y + scale;
            if ((right - left) * (bottom - top) > limit) return 0;
        }
    }
    bounds[0] = left;
    bounds[1] = top;
    bounds[2] = right;
    bounds[3] = bottom;
    return bounds;
}
