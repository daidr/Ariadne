#version 300 es
// Frost, step 1: average the backdrop over one cell (a few CSS px) per texel. Colors are
// averaged as color^gamma: above 1 the average leans to the lighter detail (light glass), below
// 1 to the darker (dark glass), which keeps the frost from looking muddy.
precision highp float;
precision highp int;

uniform sampler2D uSource;
uniform vec2 uSourceSize;
// source texels per cell
uniform float uCell;
// samples per axis
uniform int uTaps;
uniform float uGamma;

out vec4 outColor;

void main() {
  vec2 origin = (gl_FragCoord.xy - 0.5) * uCell;
  // The samples lie on a grid: each column's u and each row's v, worked out once.
  float columns[8];
  float rows[8];
  for (int i = 0; i < 8; i += 1) {
    if (i >= uTaps) break;
    vec2 uv = (origin + (vec2(float(i)) + 0.5) / float(uTaps) * uCell) / uSourceSize;
    columns[i] = uv.x;
    rows[i] = uv.y;
  }
  vec3 gamma = vec3(uGamma);
  vec3 sum = vec3(0.0);
  for (int y = 0; y < 8; y += 1) {
    if (y >= uTaps) break;
    for (int x = 0; x < 8; x += 1) {
      if (x >= uTaps) break;
      vec4 texel = texture(uSource, vec2(columns[x], rows[y]));
      sum += pow(max(texel.rgb, vec3(0.0)), gamma);
    }
  }
  // Glass reads only the frost's color, so its alpha stays opaque.
  outColor = vec4(sum / float(uTaps * uTaps), 1.0);
}
