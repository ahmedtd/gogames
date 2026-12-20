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

@fragment
fn fs_main(in: VSOut, @builtin(front_facing) front: bool) -> @location(0) vec4<f32> {
    // Sample before any branch: implicit-derivative sampling must stay in
    // uniform control flow.
    let texel = textureSample(albedo_tex, albedo_sampler, in.uv);
    if (texel.a < mat.params.x) {
        discard;
    }
    var n = normalize(in.normal);
    if (!front) {
        n = -n;
    }
    let v = normalize(u.eye.xyz - in.world);
    let key = normalize(u.key_dir.xyz);
    let fill = normalize(u.fill_dir.xyz);
    let albedo = texel.rgb * mat.tint.rgb;

    // Wrapped diffuse softens the terminator, a cheap stand-in for
    // subsurface scattering.
    let wrap = mat.params.y;
    let dk = max((dot(n, key) + wrap) / (1.0 + wrap), 0.0);
    let df = max((dot(n, fill) + wrap) / (1.0 + wrap), 0.0);
    let sky = mix(vec3<f32>(0.10, 0.09, 0.08), vec3<f32>(0.22, 0.24, 0.28), n.y * 0.5 + 0.5);
    var c = albedo * (sky + 0.95 * dk * vec3<f32>(1.0, 0.96, 0.90) + 0.30 * df * vec3<f32>(0.80, 0.88, 1.0));

    let h = normalize(key + v);
    c = c + mat.params.z * pow(max(dot(n, h), 0.0), mat.params.w) * vec3<f32>(1.0, 0.97, 0.92);
    c = c + 0.10 * pow(1.0 - max(dot(n, v), 0.0), 3.0) * vec3<f32>(0.75, 0.80, 0.90);

    if (u.params.x > 0.5) {
        c = pow(c, vec3<f32>(1.0 / 2.2));
    }
    return vec4<f32>(c, 1.0);
}
