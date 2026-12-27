// Linear blend skinning: a skinned mesh's rest vertices, posed by its
// bones, written into the shared vertex buffer where the mesh draws from.
// A vertex is 8 floats: position, normal, UV. Each rest vertex has
// MAX_INFLUENCES (bone, weight) pairs; a bone is three rows of an affine
// transform.

const MAX_INFLUENCES: u32 = 8u;

struct Job {
    rest_first: u32,  // the mesh's first rest vertex
    inf_first: u32,   // its first vertex's influences
    out_first: u32,   // its first vertex in the shared buffer
    count: u32,       // its vertices
    bone_first: u32,  // its bones' first
    _pad0: u32,
    _pad1: u32,
    _pad2: u32,
}

@group(0) @binding(0) var<storage, read> rest: array<f32>;
@group(0) @binding(1) var<storage, read> influences: array<u32>;
@group(0) @binding(2) var<storage, read> bones: array<vec4<f32>>;
@group(0) @binding(3) var<storage, read_write> vertices: array<f32>;
@group(1) @binding(0) var<uniform> job: Job;

@compute @workgroup_size(64)
fn skin(@builtin(global_invocation_id) id: vec3<u32>) {
    let i = id.x;
    if (i >= job.count) {
        return;
    }
    // The blended transform.
    var r0 = vec4<f32>(0.0);
    var r1 = vec4<f32>(0.0);
    var r2 = vec4<f32>(0.0);
    let at = (job.inf_first + i) * 2u * MAX_INFLUENCES;
    for (var k = 0u; k < MAX_INFLUENCES; k = k + 1u) {
        let w = bitcast<f32>(influences[at + 2u * k + 1u]);
        if (w != 0.0) {
            let b = (job.bone_first + influences[at + 2u * k]) * 3u;
            r0 = r0 + bones[b] * w;
            r1 = r1 + bones[b + 1u] * w;
            r2 = r2 + bones[b + 2u] * w;
        }
    }
    let s = (job.rest_first + i) * 8u;
    let p = vec4<f32>(rest[s], rest[s + 1u], rest[s + 2u], 1.0);
    let n = vec3<f32>(rest[s + 3u], rest[s + 4u], rest[s + 5u]);
    // A normal turns with the blended linear part.
    var m = vec3<f32>(dot(r0.xyz, n), dot(r1.xyz, n), dot(r2.xyz, n));
    let l = length(m);
    if (l > 0.0) {
        m = m / l;
    }
    let o = (job.out_first + i) * 8u;
    vertices[o] = dot(r0, p);
    vertices[o + 1u] = dot(r1, p);
    vertices[o + 2u] = dot(r2, p);
    vertices[o + 3u] = m.x;
    vertices[o + 4u] = m.y;
    vertices[o + 5u] = m.z;
    vertices[o + 6u] = rest[s + 6u];
    vertices[o + 7u] = rest[s + 7u];
}
