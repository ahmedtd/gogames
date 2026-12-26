// The raster backend: meshes drawn with a vertex and a fragment shader.
// material.wgsl's functions come before this (shaders.go).

struct Uniforms {
    view_proj: mat4x4<f32>,
    eye: vec4<f32>,
    key_dir: vec4<f32>,
    fill_dir: vec4<f32>,
    // x: 1 when the surface is not sRGB and the shader must encode gamma.
    params: vec4<f32>,
};

@group(0) @binding(0) var<uniform> u: Uniforms;
@group(0) @binding(1) var<storage, read> records: array<MeshRecord>;
@group(0) @binding(2) var albedo_tex: texture_2d_array<f32>;
@group(0) @binding(3) var albedo_sampler: sampler;
// Body paint (linear): r is its coverage, g its gloss times coverage.
@group(0) @binding(4) var surface_tex: texture_2d_array<f32>;
// x: the mesh drawn's record.
@group(1) @binding(0) var<uniform> slot: vec4<u32>;

struct VSOut {
    @builtin(position) clip: vec4<f32>,
    @location(0) normal: vec3<f32>,
    @location(1) world: vec3<f32>,
    @location(2) uv: vec2<f32>,
};

@vertex
fn vs_main(@location(0) pos: vec3<f32>, @location(1) normal: vec3<f32>, @location(2) uv: vec2<f32>) -> VSOut {
    var o: VSOut;
    o.clip = u.view_proj * vec4<f32>(pos, 1.0);
    o.normal = normal;
    o.world = pos;
    o.uv = uv;
    return o;
}

@fragment
fn fs_main(in: VSOut, @builtin(front_facing) front: bool) -> @location(0) vec4<f32> {
    // Sample before any branch: implicit-derivative sampling must stay in
    // uniform control flow.
    let rec = records[slot.x];
    let mat = rec.material;
    let texel = textureSample(albedo_tex, albedo_sampler, in.uv, rec.albedo_layer);
    let surf = textureSample(surface_tex, albedo_sampler, in.uv, rec.surface_layer);
    let laceFine = fwidth(in.uv.y);
    // Grain (leather's, or cloth's weave), as a bump: the height's screen derivatives tilt the
    // normal (bump mapping without tangents). It fades where cells shrink
    // below a pixel, which would only shimmer. The branch reads a
    // uniform, so the derivatives stay in uniform control flow.
    var bump = vec3<f32>(0.0);
    var bumpDet = 1.0;
    var crease = 1.0;
    if (mat.grain.x > 0.0) {
        let g = in.uv * mat.grain.y;
        let fw = fwidth(g);
        var fade = 1.0 - smoothstep(0.25, 0.7, max(fw.x, fw.y));
        var h = pebbles(g);
        if (mat.grain.w > 2.5) {
            h = twist(g);
        } else if (mat.grain.w > 0.5) {
            // A weave is a regular grid: it beats with the pixels (moire)
            // well before its threads shrink to one, so it fades sooner.
            // The pixel's size is measured on the body, in thread
            // pitches, as UV derivatives jump between triangles and
            // would fade it in patches. (UV is about 0.62 units a meter.)
            let px = max(length(dpdx(in.world)), length(dpdy(in.world)));
            let pitch = 1.0 / (mat.grain.y * 0.62);
            fade = 1.0 - smoothstep(0.15, 0.4, px / pitch);
            h = weave(g);
        }
        // Heights in meters: the grain is a fraction of a millimeter deep.
        var hm = h * mat.grain.x * 0.0004 * fade;
        var foldDepth = 0.0;
        if (mat.grain.w > 3.5) {
            // Folds: u is the phase in folds, v (flipped: see VertexStride) the depth
            // in centimeters. They fade where a fold shrinks to a few
            // pixels, measured on the body (the phase's derivatives jump
            // between triangles), and in a triangle whose corners took
            // their phase from different gathered edges, where it runs
            // far faster than folds do.
            foldDepth = max(1.0 - in.uv.y, 0.0) / 100.0;
            let px = max(length(dpdx(in.world)), length(dpdy(in.world)));
            fade = (1.0 - smoothstep(0.12, 0.3, px / mat.grain.y)) * (1.0 - smoothstep(1.5, 3.0, fwidth(in.uv.x) * mat.grain.y / px));
            h = folds(in.uv.x);
            hm = 0.7 * h * foldDepth * fade;
        }
        let dpx = dpdx(in.world);
        let dpy = dpdy(in.world);
        let nn = normalize(in.normal);
        let r1 = cross(dpy, nn);
        let r2 = cross(nn, dpx);
        bumpDet = dot(dpx, r1);
        bump = sign(bumpDet) * (dpdx(hm) * r1 + dpdy(hm) * r2);
        // A weave's gaps between threads are dark; pebbles only shade.
        // Faded, the grain keeps its mean shade (h is about 0.45 on
        // average), so the cloth's tone doesn't change with distance.
        let deep = select(0.25, 0.45, mat.grain.w > 0.5 && mat.grain.w < 2.5);
        crease = 1.0 - deep + deep * mix(0.45, h, fade);
        if (mat.grain.w > 3.5) {
            // A fold's trough is in its neighbours' shadow.
            let shade = 0.4 * clamp(foldDepth / 0.004, 0.0, 1.0);
            crease = 1.0 - shade * (1.0 - mix(0.6, h, fade));
        }
    }
    if (texel.a < mat.params.x) {
        discard;
    }
    if (mat.grain.w > 1.5 && mat.grain.w < 2.5) {
        // Meshes carry texture coordinates with v flipped (see VertexStride).
        let cover = lace(vec2<f32>(in.uv.x, 1.0 - in.uv.y), mat.grain.y, laceFine);
        if (cover <= 0.0) {
            discard;
        }
        crease = cover;
    }
    var n = normalize(in.normal);
    if (mat.grain.x > 0.0) {
        n = normalize(abs(bumpDet) * n - bump);
    }
    if (!front) {
        n = -n;
    }
    let v = normalize(u.eye.xyz - in.world);
    let albedo = texel.rgb * mat.tint.rgb * crease;
    let shaded = light(mat, albedo, n, v, normalize(u.key_dir.xyz), normalize(u.fill_dir.xyz), surf.r, surf.g, 1.0);
    // Gamma is encoded before premultiplying, as the blend expects.
    let alpha = shaded.a;
    var lit = shaded.rgb / alpha;
    if (u.params.x > 0.5) {
        lit = pow(lit, vec3<f32>(1.0 / 2.2));
    }
    return vec4<f32>(lit * alpha, alpha);
}
