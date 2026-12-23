struct Uniforms {
    view_proj: mat4x4<f32>,
    eye: vec4<f32>,
    key_dir: vec4<f32>,
    fill_dir: vec4<f32>,
    // x: 1 when the surface is not sRGB and the shader must encode gamma.
    params: vec4<f32>,
};

struct Material {
    tint: vec4<f32>,
    // x: alpha cutoff, y: diffuse wrap, z: specular strength, w: shininess.
    params: vec4<f32>,
    // x: leather grain strength (0: smooth), y: grain cells per UV unit,
    // z: a sheer material's opacity seen straight on (0: opaque).
    grain: vec4<f32>,
};

@group(0) @binding(0) var<uniform> u: Uniforms;
@group(1) @binding(0) var<uniform> mat: Material;
@group(1) @binding(1) var albedo_tex: texture_2d<f32>;
@group(1) @binding(2) var albedo_sampler: sampler;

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

// hash2 is a random number in [0, 1) for a lattice cell.
fn hash2(p: vec2<i32>, k: u32) -> f32 {
    var h = bitcast<u32>(p.x) * 374761393u + bitcast<u32>(p.y) * 668265263u + k * 2246822519u;
    h = (h ^ (h >> 13u)) * 1274126177u;
    h = h ^ (h >> 16u);
    return f32(h & 0xffffffu) / 16777216.0;
}

// pebbles is leather's grain as a height in [0, 1]: rounded cells
// (cellular noise) parted by creases.
fn pebbles(p: vec2<f32>) -> f32 {
    let i = vec2<i32>(floor(p));
    let f = fract(p);
    var f1 = 8.0;
    var f2 = 8.0;
    for (var y = -1; y <= 1; y++) {
        for (var x = -1; x <= 1; x++) {
            let c = i + vec2<i32>(x, y);
            let q = vec2<f32>(f32(x), f32(y)) + vec2<f32>(hash2(c, 0u), hash2(c, 1u)) - f;
            let d = dot(q, q);
            if (d < f1) {
                f2 = f1;
                f1 = d;
            } else if (d < f2) {
                f2 = d;
            }
        }
    }
    return smoothstep(0.0, 0.5, sqrt(f2) - sqrt(f1));
}

@fragment
fn fs_main(in: VSOut, @builtin(front_facing) front: bool) -> @location(0) vec4<f32> {
    // Sample before any branch: implicit-derivative sampling must stay in
    // uniform control flow.
    let texel = textureSample(albedo_tex, albedo_sampler, in.uv);
    // Leather grain, as a bump: the height's screen derivatives tilt the
    // normal (bump mapping without tangents). It fades where cells shrink
    // below a pixel, which would only shimmer. The branch reads a
    // uniform, so the derivatives stay in uniform control flow.
    var bump = vec3<f32>(0.0);
    var bumpDet = 1.0;
    var crease = 1.0;
    if (mat.grain.x > 0.0) {
        let g = in.uv * mat.grain.y;
        let fw = fwidth(g);
        let fade = 1.0 - smoothstep(0.25, 0.7, max(fw.x, fw.y));
        let h = pebbles(g);
        // Heights in meters: the grain is a fraction of a millimeter deep.
        let hm = h * mat.grain.x * 0.0004 * fade;
        let dpx = dpdx(in.world);
        let dpy = dpdy(in.world);
        let nn = normalize(in.normal);
        let r1 = cross(dpy, nn);
        let r2 = cross(nn, dpx);
        bumpDet = dot(dpx, r1);
        bump = sign(bumpDet) * (dpdx(hm) * r1 + dpdy(hm) * r2);
        crease = mix(1.0, 0.75 + 0.25 * h, fade);
    }
    if (texel.a < mat.params.x) {
        discard;
    }
    var n = normalize(in.normal);
    if (mat.grain.x > 0.0) {
        n = normalize(abs(bumpDet) * n - bump);
    }
    if (!front) {
        n = -n;
    }
    let v = normalize(u.eye.xyz - in.world);
    let key = normalize(u.key_dir.xyz);
    let fill = normalize(u.fill_dir.xyz);
    let albedo = texel.rgb * mat.tint.rgb * crease;

    // Wrapped diffuse softens the terminator, a cheap stand-in for
    // subsurface scattering.
    let wrap = mat.params.y;
    let dk = max((dot(n, key) + wrap) / (1.0 + wrap), 0.0);
    let df = max((dot(n, fill) + wrap) / (1.0 + wrap), 0.0);
    let sky = mix(vec3<f32>(0.10, 0.09, 0.08), vec3<f32>(0.22, 0.24, 0.28), n.y * 0.5 + 0.5);
    let c = albedo * (sky + 0.95 * dk * vec3<f32>(1.0, 0.96, 0.90) + 0.30 * df * vec3<f32>(0.80, 0.88, 1.0));

    let h = normalize(key + v);
    var shine = mat.params.z * pow(max(dot(n, h), 0.0), mat.params.w) * vec3<f32>(1.0, 0.97, 0.92);
    shine = shine + 0.10 * pow(1.0 - max(dot(n, v), 0.0), 3.0) * vec3<f32>(0.75, 0.80, 0.90);

    // A sheer layer lets through (1 - a0) of the light seen straight on,
    // and that to the power 1/cos(angle) at a slant, as the path through
    // it grows: opaque at grazing angles. Its shine sits on top whatever
    // shows through, so the output is premultiplied.
    var alpha = 1.0;
    if (mat.grain.z > 0.0) {
        let cosv = max(abs(dot(n, v)), 0.05);
        alpha = 1.0 - pow(1.0 - mat.grain.z, 1.0 / cosv);
    }
    var lit = c + shine / alpha;
    if (u.params.x > 0.5) {
        lit = pow(lit, vec3<f32>(1.0 / 2.2));
    }
    return vec4<f32>(lit * alpha, alpha);
}
