// The ray-traced backend: a full-screen triangle whose fragments cast the
// camera's rays with ray queries, and shade what they hit with
// material.wgsl's functions (which come before this; shaders.go).

enable wgpu_ray_query;

struct RayUniforms {
    // The camera: w of eye is tan(fov_y / 2), of right the aspect.
    eye: vec4<f32>,
    right: vec4<f32>,
    up: vec4<f32>,
    back: vec4<f32>,
    key_dir: vec4<f32>,
    fill_dir: vec4<f32>,
    // The viewport, in framebuffer pixels: x, y, width, height.
    viewport: vec4<f32>,
    // x: 1 when the surface is not sRGB and the shader must encode gamma;
    // y, z: the near and far distances.
    params: vec4<f32>,
};

@group(0) @binding(0) var<uniform> u: RayUniforms;
@group(0) @binding(1) var<storage, read> records: array<MeshRecord>;
@group(0) @binding(2) var albedo_tex: texture_2d_array<f32>;
@group(0) @binding(3) var albedo_sampler: sampler;
@group(0) @binding(4) var surface_tex: texture_2d_array<f32>;
// The shared vertices, 8 floats each: position, normal, UV.
@group(0) @binding(5) var<storage, read> vertices: array<f32>;
@group(0) @binding(6) var<storage, read> indices: array<u32>;
@group(0) @binding(7) var scene: acceleration_structure;

@vertex
fn vs_main(@builtin(vertex_index) i: u32) -> @builtin(position) vec4<f32> {
    // One triangle over the whole viewport.
    let p = vec2<f32>(f32((i << 1u) & 2u), f32(i & 2u));
    return vec4<f32>(p * 2.0 - 1.0, 0.0, 1.0);
}

// Hit is what a ray found on a triangle: its position, its normal facing
// the ray, its UV, and its mesh's record.
struct Hit {
    world: vec3<f32>,
    normal: vec3<f32>,
    uv: vec2<f32>,
    rec: MeshRecord,
};

fn vertex_pos(v: u32) -> vec3<f32> {
    return vec3<f32>(vertices[8u * v], vertices[8u * v + 1u], vertices[8u * v + 2u]);
}

fn vertex_normal(v: u32) -> vec3<f32> {
    return vec3<f32>(vertices[8u * v + 3u], vertices[8u * v + 4u], vertices[8u * v + 5u]);
}

fn vertex_uv(v: u32) -> vec2<f32> {
    return vec2<f32>(vertices[8u * v + 6u], vertices[8u * v + 7u]);
}

// hit_of interpolates a triangle intersection's surface, seen along dir.
fn hit_of(x: RayIntersection, dir: vec3<f32>) -> Hit {
    var h: Hit;
    h.rec = records[x.instance_custom_data];
    let i = h.rec.first_index + 3u * x.primitive_index;
    let v0 = h.rec.first_vertex + indices[i];
    let v1 = h.rec.first_vertex + indices[i + 1u];
    let v2 = h.rec.first_vertex + indices[i + 2u];
    let b = vec3<f32>(1.0 - x.barycentrics.x - x.barycentrics.y, x.barycentrics);
    let p0 = vertex_pos(v0);
    let p1 = vertex_pos(v1);
    let p2 = vertex_pos(v2);
    h.world = p0 * b.x + p1 * b.y + p2 * b.z;
    h.uv = vertex_uv(v0) * b.x + vertex_uv(v1) * b.y + vertex_uv(v2) * b.z;
    var n = normalize(vertex_normal(v0) * b.x + vertex_normal(v1) * b.y + vertex_normal(v2) * b.z);
    // Back faces, as the rasterizer has them: wound clockwise on screen,
    // their geometric normal facing away from the eye. The normal is
    // flipped there, as the raster shader does.
    if (dot(cross(p1 - p0, p2 - p0), dir) > 0.0) {
        n = -n;
    }
    h.normal = n;
    return h;
}

@fragment
fn fs_main(@builtin(position) frag: vec4<f32>) -> @location(0) vec4<f32> {
    let s = (frag.xy - u.viewport.xy) / u.viewport.zw;
    let ndc = vec2<f32>(s.x * 2.0 - 1.0, 1.0 - s.y * 2.0);
    let t = u.eye.w;
    let dir = normalize(-u.back.xyz + u.right.xyz * (ndc.x * t * u.right.w) + u.up.xyz * (ndc.y * t));

    var rq: ray_query;
    rayQueryInitialize(&rq, scene, RayDesc(0u, 0xFFu, u.params.y, u.params.z, u.eye.xyz, dir));
    rayQueryProceed(&rq);
    let x = rayQueryGetCommittedIntersection(&rq);
    if (x.kind != RAY_QUERY_INTERSECTION_TRIANGLE) {
        discard; // the clear colour shows
    }
    let h = hit_of(x, dir);
    let mat = h.rec.material;
    let texel = textureSampleLevel(albedo_tex, albedo_sampler, h.uv, h.rec.albedo_layer, 0.0);
    let surf = textureSampleLevel(surface_tex, albedo_sampler, h.uv, h.rec.surface_layer, 0.0);
    let albedo = texel.rgb * mat.tint.rgb;
    let shaded = light(mat, albedo, h.normal, -dir, normalize(u.key_dir.xyz), normalize(u.fill_dir.xyz), surf.r, surf.g);
    var lit = shaded.rgb / shaded.a;
    if (u.params.x > 0.5) {
        lit = pow(lit, vec3<f32>(1.0 / 2.2));
    }
    return vec4<f32>(lit, 1.0);
}
