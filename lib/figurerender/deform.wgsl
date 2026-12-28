// Deformers: meshes made on the GPU each frame from a few points the CPU
// sends (a cloth's particles), by a chain of jobs over a block of words
// (u32, or f32 by bitcast) in the deform buffer:
//
//   blend: points from weighted taps of the source points, lifted along
//          their tapped normals;
//   place: points on a mesh, as clothing.DressPart.Place puts them;
//   hair:  points skinned by bones, and blended towards their places on
//          a grid of particles (figure.HairRig);
//   strand: hair cards' points, on a blend of guide strands
//          (hairstyle.Grown.Place);
//   emit:  a mesh's vertices into the shared vertex buffer, with normals
//          from its polygons (Newell's), one-sided or two (an inner face
//          a little inside, facing in).
//
// A point or normal is 3 f32 words. NONE marks an absent array.

const NONE: u32 = 0xffffffffu;

struct Job {
    count: u32,
    out_first: u32, // emit: the first vertex written
    a0: u32, a1: u32, a2: u32, a3: u32,
    a4: u32, a5: u32, a6: u32, a7: u32,
    a8: u32, a9: u32, a10: u32, a11: u32,
    _pad0: u32, _pad1: u32,
}

@group(0) @binding(0) var<storage, read_write> words: array<u32>;
@group(0) @binding(1) var<storage, read_write> vertices: array<f32>;
@group(1) @binding(0) var<uniform> job: Job;

fn f(at: u32) -> f32 {
    return bitcast<f32>(words[at]);
}

fn v3(at: u32, i: u32) -> vec3<f32> {
    let s = at + 3u * i;
    return vec3<f32>(f(s), f(s + 1u), f(s + 2u));
}

fn put3(at: u32, i: u32, v: vec3<f32>) {
    let s = at + 3u * i;
    words[s] = bitcast<u32>(v.x);
    words[s + 1u] = bitcast<u32>(v.y);
    words[s + 2u] = bitcast<u32>(v.z);
}

fn unit(v: vec3<f32>) -> vec3<f32> {
    let l = length(v);
    if (l > 0.0) {
        return v / l;
    }
    return v;
}

// blend: a0 tap starts (count + 1), a1 tap points, a2 tap weights, a3
// lifts (or NONE), a4 source points, a5 source normals, a6 out points.
@compute @workgroup_size(64)
fn blend(@builtin(global_invocation_id) id: vec3<u32>) {
    let i = id.x;
    if (i >= job.count) {
        return;
    }
    let lo = words[job.a0 + i];
    let hi = words[job.a0 + i + 1u];
    var p = vec3<f32>(0.0);
    for (var j = lo; j < hi; j = j + 1u) {
        p = p + v3(job.a4, words[job.a1 + j]) * f(job.a2 + j);
    }
    if (job.a3 != NONE) {
        let l = f(job.a3 + i);
        if (l != 0.0) {
            var n = vec3<f32>(0.0);
            for (var j = lo; j < hi; j = j + 1u) {
                n = n + v3(job.a5, words[job.a1 + j]) * f(job.a2 + j);
            }
            let ln = length(n);
            if (ln > 0.0) {
                p = p + n * (l / ln);
            }
        }
    }
    put3(job.a6, i, p);
}

// place: a0 points (POINT_WORDS each: V[3], W[3], V2[3], W2[3], Lift,
// Off[2], Frame[2], Frame2[2], Mix), a1 mesh points, a2 mesh normals, a3
// out points.
const POINT_WORDS: u32 = 20u;

@compute @workgroup_size(64)
fn place(@builtin(global_invocation_id) id: vec3<u32>) {
    let i = id.x;
    if (i >= job.count) {
        return;
    }
    let q = job.a0 + i * POINT_WORDS;
    var x = vec3<f32>(0.0);
    var n = vec3<f32>(0.0);
    for (var k = 0u; k < 3u; k = k + 1u) {
        let w = f(q + 3u + k);
        if (w != 0.0) {
            let v = words[q + k];
            x = x + v3(job.a1, v) * w;
            n = n + v3(job.a2, v) * w;
        }
        let w2 = f(q + 9u + k);
        if (w2 != 0.0) {
            let v = words[q + 6u + k];
            x = x + v3(job.a1, v) * w2;
            n = n + v3(job.a2, v) * w2;
        }
    }
    let fr0 = words[q + 15u];
    let fr1 = words[q + 16u];
    let mix_ = f(q + 19u);
    if (fr0 != fr1) {
        // A frame's vertices are spread along a hem: their normals are
        // steadier than those of the slivers a cut leaves on it, but
        // tilted where it curves, so the two are averaged.
        var fn_ = v3(job.a2, fr0) + v3(job.a2, fr1);
        if (mix_ > 0.0) {
            let f2 = v3(job.a2, words[q + 17u]) + v3(job.a2, words[q + 18u]);
            fn_ = fn_ * (1.0 - mix_) + f2 * mix_;
        }
        n = unit(n) + unit(fn_);
    }
    n = unit(n);
    x = x + n * f(q + 12u);
    let off = vec2<f32>(f(q + 13u), f(q + 14u));
    if (off.x != 0.0 || off.y != 0.0) {
        var e1 = v3(job.a1, words[q + 1u]) - v3(job.a1, words[q]);
        if (fr0 != fr1) {
            e1 = v3(job.a1, fr1) - v3(job.a1, fr0);
        }
        e1 = unit(e1 - n * dot(e1, n));
        if (mix_ > 0.0) {
            var g = v3(job.a1, words[q + 18u]) - v3(job.a1, words[q + 17u]);
            g = unit(g - n * dot(g, n));
            e1 = unit(e1 * (1.0 - mix_) + g * mix_);
        }
        let e2 = cross(n, e1);
        x = x + e1 * off.x + e2 * off.y;
    }
    put3(job.a3, i, x);
}

// hair: a0 points (HAIR_WORDS each: bone[8], weight[8], rest[3], the
// grid's share, the row and column (i32) before the grid point's, its
// Catmull-Rom weights across [4] and down [4], its offset along the
// grid's down, across and out [3]), a1 bone transforms (three rows of an
// affine each: 12 f32), a2 grid points, a3 the grid's directions across
// it, a4 down it, a5 the grid's columns, a6 its rows (counts), a7 out
// points. figure.HairRig.Place is the same on the CPU.
const HAIR_WORDS: u32 = 33u;

@compute @workgroup_size(64)
fn hair(@builtin(global_invocation_id) id: vec3<u32>) {
    let i = id.x;
    if (i >= job.count) {
        return;
    }
    let q = job.a0 + i * HAIR_WORDS;
    var r0 = vec4<f32>(0.0);
    var r1 = vec4<f32>(0.0);
    var r2 = vec4<f32>(0.0);
    for (var k = 0u; k < 8u; k = k + 1u) {
        let w = f(q + 8u + k);
        if (w != 0.0) {
            let b = job.a1 + words[q + k] * 12u;
            r0 = r0 + vec4<f32>(f(b), f(b + 1u), f(b + 2u), f(b + 3u)) * w;
            r1 = r1 + vec4<f32>(f(b + 4u), f(b + 5u), f(b + 6u), f(b + 7u)) * w;
            r2 = r2 + vec4<f32>(f(b + 8u), f(b + 9u), f(b + 10u), f(b + 11u)) * w;
        }
    }
    let rest = vec4<f32>(f(q + 16u), f(q + 17u), f(q + 18u), 1.0);
    var p = vec3<f32>(dot(r0, rest), dot(r1, rest), dot(r2, rest));
    let share = f(q + 19u);
    if (share > 0.0) {
        let i0 = bitcast<i32>(words[q + 20u]);
        let j0 = bitcast<i32>(words[q + 21u]);
        let cols = i32(job.a5);
        let rows = i32(job.a6);
        var g = vec3<f32>(0.0);
        var d = vec3<f32>(0.0);
        var a = vec3<f32>(0.0);
        for (var r = 0; r < 4; r = r + 1) {
            let row = clamp(i0 + r, 0, rows - 1);
            let wv = f(q + 26u + u32(r));
            for (var c = 0; c < 4; c = c + 1) {
                let col = clamp(j0 + c, 0, cols - 1);
                let w = wv * f(q + 22u + u32(c));
                let k = u32(row * cols + col);
                g = g + v3(job.a2, k) * w;
                a = a + v3(job.a3, k) * w;
                d = d + v3(job.a4, k) * w;
            }
        }
        var n = cross(d, a);
        if (length(n) > 1e-12) {
            n = normalize(n);
        } else {
            n = vec3<f32>(0.0, 0.0, -1.0);
        }
        if (length(d) > 1e-12) {
            d = normalize(d);
        } else {
            d = vec3<f32>(0.0, -1.0, 0.0);
        }
        a = cross(n, d);
        g = g + d * f(q + 30u) + a * f(q + 31u) + n * f(q + 32u);
        p = mix(p, g, share);
    }
    put3(job.a7, i, p);
}

// strand: a0 points (STRAND_WORDS each: the first point of each of three
// guides (u32), their weights [3], the segment along them (u32) and the
// fraction of it, and the offset across and out [2]), a1 the guides'
// points, a2 their out directions, a3 out points. hairstyle.Grown.Place
// is the same on the CPU.
const STRAND_WORDS: u32 = 10u;

fn unit_or(v: vec3<f32>, or: vec3<f32>) -> vec3<f32> {
    let l = length(v);
    if (l > 1e-12) {
        return v / l;
    }
    return or;
}

@compute @workgroup_size(64)
fn strand(@builtin(global_invocation_id) id: vec3<u32>) {
    let i = id.x;
    if (i >= job.count) {
        return;
    }
    let q = job.a0 + i * STRAND_WORDS;
    let seg = words[q + 6u];
    let t = f(q + 7u);
    var c = vec3<f32>(0.0);
    var tan = vec3<f32>(0.0);
    var n = vec3<f32>(0.0);
    for (var k = 0u; k < 3u; k = k + 1u) {
        let w = f(q + 3u + k);
        if (w == 0.0) {
            continue;
        }
        let j = words[q + k] + seg;
        let p0 = v3(job.a1, j);
        let p1 = v3(job.a1, j + 1u);
        let n0 = v3(job.a2, j);
        let n1 = v3(job.a2, j + 1u);
        c = c + (p0 + (p1 - p0) * t) * w;
        tan = tan + (p1 - p0) * w;
        n = n + (n0 + (n1 - n0) * t) * w;
    }
    let across = unit_or(cross(tan, n), vec3<f32>(1.0, 0.0, 0.0));
    let o = unit_or(cross(across, tan), vec3<f32>(0.0, 0.0, -1.0));
    put3(job.a3, i, c + across * f(q + 8u) + o * f(q + 9u));
}

// emit: count vertices; a0 points, a1 polygon starts by point (CSR over
// a2), a2 polygons, a3 polygon vertex starts (CSR over a4), a4 polygon
// vertices, a5 each vertex's point (or NONE: vertex i is point i), a6
// UVs (2 f32 a vertex), a7 sides (1 or 2), a8 the inner face's depth
// (f32), a9 out normals by point (or NONE).
@compute @workgroup_size(64)
fn emit(@builtin(global_invocation_id) id: vec3<u32>) {
    let i = id.x;
    if (i >= job.count) {
        return;
    }
    var pi = i;
    if (job.a5 != NONE) {
        pi = words[job.a5 + i];
    }
    var n = vec3<f32>(0.0);
    for (var j = words[job.a1 + pi]; j < words[job.a1 + pi + 1u]; j = j + 1u) {
        let poly = words[job.a2 + j];
        let lo = words[job.a3 + poly];
        let hi = words[job.a3 + poly + 1u];
        // Newell's method: the area vector of a polygon, planar or not,
        // about its first point (in f32, absolute positions a metre out
        // would swamp a thread's millimetres).
        let o = v3(job.a0, words[job.a4 + lo]);
        for (var k = lo + 1u; k + 1u < hi; k = k + 1u) {
            n = n + cross(v3(job.a0, words[job.a4 + k]) - o, v3(job.a0, words[job.a4 + k + 1u]) - o);
        }
    }
    n = unit(n);
    let p = v3(job.a0, pi);
    if (job.a9 != NONE) {
        put3(job.a9, pi, n);
    }
    let uv = vec2<f32>(f(job.a6 + 2u * i), f(job.a6 + 2u * i + 1u));
    var o = (job.out_first + i) * 8u;
    vertices[o] = p.x;
    vertices[o + 1u] = p.y;
    vertices[o + 2u] = p.z;
    vertices[o + 3u] = n.x;
    vertices[o + 4u] = n.y;
    vertices[o + 5u] = n.z;
    vertices[o + 6u] = uv.x;
    vertices[o + 7u] = uv.y;
    if (job.a7 == 2u) {
        let q = p - n * bitcast<f32>(job.a8);
        o = (job.out_first + job.count + i) * 8u;
        vertices[o] = q.x;
        vertices[o + 1u] = q.y;
        vertices[o + 2u] = q.z;
        vertices[o + 3u] = -n.x;
        vertices[o + 4u] = -n.y;
        vertices[o + 5u] = -n.z;
        vertices[o + 6u] = uv.x;
        vertices[o + 7u] = uv.y;
    }
}
