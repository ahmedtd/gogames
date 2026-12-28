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
    return shade_fragment(in, front, false);
}

// fs_blend draws the blended meshes: sheer ones, and fringes (the texels
// a fringed cutout's opaque pass discarded, down to its floor, blended
// by their alpha).
@fragment
fn fs_blend(in: VSOut, @builtin(front_facing) front: bool) -> @location(0) vec4<f32> {
    return shade_fragment(in, front, true);
}

fn shade_fragment(in: VSOut, front: bool, blended: bool) -> vec4<f32> {
    // Sample before any branch: implicit-derivative sampling must stay in
    // uniform control flow.
    let rec = records[slot.x];
    let mat = rec.material;
    let texel = textureSample(albedo_tex, albedo_sampler, in.uv, rec.albedo_layer);
    let surf = textureSample(surface_tex, albedo_sampler, in.uv, rec.surface_layer);
    let laceFine = fwidth(in.uv.y);
    // The surface's direction of increasing v (hair's strands), from the
    // screen derivatives: dP/dv = (ux dP/dy - uy dP/dx) / det.
    let wx = dpdx(in.world);
    let wy = dpdy(in.world);
    let ux = dpdx(in.uv);
    let uy = dpdy(in.uv);
    let strand = ux.x * wy - uy.x * wx;
    // Grain (material.wgsl's grain), as a bump: the height's screen
    // derivatives tilt the normal (bump mapping without tangents). The
    // branch reads a uniform, so the derivatives stay in uniform control
    // flow.
    var bump = vec3<f32>(0.0);
    var bumpDet = 1.0;
    var crease = 1.0;
    if (mat.grain.x > 0.0) {
        let fw = fwidth(in.uv * mat.grain.y);
        let px = max(length(dpdx(in.world)), length(dpdy(in.world)));
        let gs = grain(mat, in.uv, max(fw.x, fw.y), px, fwidth(in.uv.x));
        let hm = gs.height;
        let dpx = dpdx(in.world);
        let dpy = dpdy(in.world);
        let nn = normalize(in.normal);
        let r1 = cross(dpy, nn);
        let r2 = cross(nn, dpx);
        bumpDet = dot(dpx, r1);
        bump = sign(bumpDet) * (dpdx(hm) * r1 + dpdy(hm) * r2);
        crease = gs.crease;
    }
    let fringed = mat.extra.x > 0.0 && mat.params.x > 0.0;
    var alpha_in = 1.0;
    if (blended && fringed) {
        // The fringe: what the opaque pass left, down to the floor.
        if (texel.a >= mat.params.x || texel.a < mat.extra.x) {
            discard;
        }
        alpha_in = texel.a;
    } else if (texel.a < mat.params.x) {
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
    var shaded: vec4<f32>;
    if (is_hair(mat)) {
        // The strand direction, in the surface (sign doesn't matter but
        // for the lobes' shift, which is small).
        var t = strand - n * dot(strand, n);
        t = t / max(length(t), 1e-12);
        shaded = hair_light(mat, albedo, n, t, v, normalize(u.key_dir.xyz), normalize(u.fill_dir.xyz), 1.0);
    } else {
        shaded = light(mat, albedo, n, v, normalize(u.key_dir.xyz), normalize(u.fill_dir.xyz), surf.r, surf.g, 1.0);
    }
    shaded = vec4<f32>(shaded.rgb * alpha_in, shaded.a * alpha_in);
    // Gamma is encoded before premultiplying, as the blend expects.
    let alpha = shaded.a;
    var lit = shaded.rgb / alpha;
    if (u.params.x > 0.5) {
        lit = pow(lit, vec3<f32>(1.0 / 2.2));
    }
    return vec4<f32>(lit * alpha, alpha);
}
