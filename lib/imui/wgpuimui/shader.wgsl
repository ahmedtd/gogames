// imui draw lists. Positions are framebuffer pixels, UVs texels; colors
// (vertex and texture) are sRGB-encoded with straight alpha, and are
// decoded to linear when the target is an sRGB format.

struct Uniforms {
    size: vec2<f32>,
    srgb: f32,
    pad: f32,
}

@group(0) @binding(0) var<uniform> u: Uniforms;
@group(0) @binding(1) var samp: sampler;
@group(1) @binding(0) var tex: texture_2d<f32>;

struct VSOut {
    @builtin(position) pos: vec4<f32>,
    @location(0) uv: vec2<f32>,
    @location(1) col: vec4<f32>,
}

@vertex
fn vs_main(@location(0) pos: vec2<f32>, @location(1) uv: vec2<f32>, @location(2) col: vec4<f32>) -> VSOut {
    var o: VSOut;
    o.pos = vec4<f32>(pos.x / u.size.x * 2.0 - 1.0, 1.0 - pos.y / u.size.y * 2.0, 0.0, 1.0);
    o.uv = uv;
    o.col = col;
    return o;
}

fn to_linear(c: vec3<f32>) -> vec3<f32> {
    let lo = c / 12.92;
    let hi = pow((c + vec3<f32>(0.055)) / 1.055, vec3<f32>(2.4));
    return select(hi, lo, c <= vec3<f32>(0.04045));
}

@fragment
fn fs_main(in: VSOut) -> @location(0) vec4<f32> {
    let dims = vec2<f32>(textureDimensions(tex));
    var c = in.col * textureSample(tex, samp, in.uv / dims);
    if (u.srgb > 0.5) {
        c = vec4<f32>(to_linear(c.rgb), c.a);
    }
    return c;
}
