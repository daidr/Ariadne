# Duo glass renderer

This directory is a source port of [Liquid Glass at 31213aff](https://github.com/unzoid/liquid-glass/tree/31213aff287d147e844105eb0bd365fbd75cad3e/packages/liquid-glass/src).
The [MIT notice](../../public/third-party/liquid-glass.txt) ships with the web app.
Ariadne maintains the renderer here. Vite compiles the worker and imports the GLSL sources as text.

## Rendering

- `capture/` collects the backdrop behind the controls. `scene/` tracks changes and schedules a shared worker for the rail and its menu. `protocol.ts` describes their messages.
- `core/` resolves material and tint. `render/` draws into OffscreenCanvas with WebGL2. The shaders use a constant overhead light. The port omits pointer and orientation tracking, angle interpolation and per-material light uniforms.
- `scene/ios/` controls WebKit frame pacing and interpolation. The Vue binding can glide an SVG icon directly. An explicit theme switch clears the scene's adaptive color history.
- `motion/` contains the button and menu springs. The Vue bindings in `../components/duo-rail-press.ts` and `../components/duo-menu-motion.ts` drive their geometry and synchronize the DOM with presented frames.
- `../components/duo-rail-motion.ts` adapts the pinned revision's `react/morph.tsx` and `react/group.tsx`. Each optional slot has its own reversible spring. The buttons share one persistent surface at rest, during press and drag, and throughout a morph. Each shape carries its own tint.

## Local rendering optimizations

- While scrolling, the capture pass defers off-glass updates to idle time. Resting clear controls use a smaller read margin. Morphing, pressed and frosted controls keep the larger margin.
- The worker tracks clips that bound each scrolling item's contribution to a lens. It retains the page-wide scroll version for the backdrop texture so a newly expanded menu sees the current page. Keep the clip depth and shadow bounds in `render/display-list.ts` consistent with the item shaders.
- While scroll offsets change, the worker paints the full optical and blur footprint and omits the extra cache margin. The next scroll would invalidate that margin.
- The shared WebGL buffer reserves room for an opening panel and a splitting group. A short size history limits reallocation and retires large buffers after a collapse. The worker clips dirty copies to the union of the old and new shader scissors so shrinking shapes erase their shadows without copying unused margins.

## Integration and verification

`DuoSafeAreaRail.vue` owns the scene through `duo-rail-glass.ts`. `DuoRailMenu.vue` measures the trigger and rail padding, chooses the direction with more room, and limits the scrolling content. The right edge stays aligned with the button. `pwa.css` supplies the tint and fallback appearance.

When updating the port, compare the shader and protocol changes together, retain the license, and run `bun run test packages/web/src/components/duo-safe-area-rail.test.ts packages/web/src/duo-glass/render` from the repository root.
Verify the production worker on iOS with moving text behind the rail, rapid open/close, rotation, short viewports, and both themes. Also check the fallback with OffscreenCanvas unavailable.
