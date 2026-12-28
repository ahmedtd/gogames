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
    // y, z: the near and far distances; w: the texture layers' size.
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

// The instance masks (ray.go): opaque meshes, those with holes (an alpha
// cutoff, or lace), and sheer ones.
const MASK_OPAQUE: u32 = 1u;
const MASK_CUTOUT: u32 = 2u;
const MASK_SHEER: u32 = 4u;
// The same kinds for meshes that cast no shadow (ray.go's noShadowShift):
// the camera's rays find them, the key light's don't.
const MASK_OPAQUE_UNSHADOWING: u32 = 8u;
const MASK_CUTOUT_UNSHADOWING: u32 = 16u;
const MASK_SHEER_UNSHADOWING: u32 = 32u;

// The most sheer layers a ray sees through.
const MAX_LAYERS: i32 = 4;

// The clear colour, linear, which sheer layers are seen against.
const BACKGROUND: vec3<f32> = vec3<f32>(0.035, 0.04, 0.05);

@vertex
fn vs_main(@builtin(vertex_index) i: u32) -> @builtin(position) vec4<f32> {
    // One triangle over the whole viewport.
    let p = vec2<f32>(f32((i << 1u) & 2u), f32(i & 2u));
    return vec4<f32>(p * 2.0 - 1.0, 0.0, 1.0);
}

// Hit is what a ray found on a triangle: its position, its normal and its
// face's facing the ray, its UV, how many UV units a meter of it spans,
// and its mesh's record.
struct Hit {
    world: vec3<f32>,
    // lifted is world moved out onto the smooth surface the vertex
    // normals describe, for shadow rays to start from.
    lifted: vec3<f32>,
    normal: vec3<f32>,
    face: vec3<f32>,
    uv: vec2<f32>,
    uv_per_m: f32,
    // grad_u and grad_v are the UV's gradients across the triangle, per
    // meter, for bumps; back says the ray met its back face.
    grad_u: vec3<f32>,
    grad_v: vec3<f32>,
    back: bool,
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
    let t0 = vertex_uv(v0);
    let t1 = vertex_uv(v1);
    let t2 = vertex_uv(v2);
    h.world = p0 * b.x + p1 * b.y + p2 * b.z;
    h.uv = t0 * b.x + t1 * b.y + t2 * b.z;
    let g = cross(p1 - p0, p2 - p0);
    let e = t1 - t0;
    let f = t2 - t0;
    h.uv_per_m = sqrt(abs(e.x * f.y - e.y * f.x) / max(length(g), 1e-12));
    // The gradients: in the triangle's plane, with grad . edge the UV's
    // change along each edge.
    let e1 = p1 - p0;
    let e2 = p2 - p0;
    let a = dot(e1, e1);
    let bb = dot(e1, e2);
    let c = dot(e2, e2);
    let den = max(a * c - bb * bb, 1e-20);
    h.grad_u = ((e.x * c - f.x * bb) * e1 + (f.x * a - e.x * bb) * e2) / den;
    h.grad_v = ((e.y * c - f.y * bb) * e1 + (f.y * a - e.y * bb) * e2) / den;
    var n0 = vertex_normal(v0);
    var n1 = vertex_normal(v1);
    var n2 = vertex_normal(v2);
    var face = normalize(g);
    // Back faces, as the rasterizer has them: wound clockwise on screen,
    // their geometric normal facing away from the eye. The normal is
    // flipped there, as the raster shader does.
    h.back = dot(g, dir) > 0.0;
    if (h.back) {
        n0 = -n0;
        n1 = -n1;
        n2 = -n2;
        face = -face;
    }
    h.normal = normalize(n0 * b.x + n1 * b.y + n2 * b.z);
    h.face = face;
    // The shadow terminator: a coarse mesh's facets shadow their
    // neighbours where its smooth normals say the light reaches. Shadow
    // rays start from the point lifted onto each corner's tangent plane
    // (where that is outwards), blended (Hanika, "Hacking the shadow
    // terminator", 2021).
    h.lifted = lift(h.world, p0, normalize(n0)) * b.x + lift(h.world, p1, normalize(n1)) * b.y + lift(h.world, p2, normalize(n2)) * b.z;
    return h;
}

// lift is p moved onto the tangent plane at corner c of normal n, if
// that is outwards.
fn lift(p: vec3<f32>, c: vec3<f32>, n: vec3<f32>) -> vec3<f32> {
    let d = dot(p - c, n);
    return p - min(d, 0.0) * n;
}

// footprint is how wide a pixel's cone of rays is at distance t, in
// meters (a ray cone, from the eye).
fn footprint(t: f32) -> f32 {
    return t * 2.0 * u.eye.w / u.viewport.w;
}

// lod is the mip level for a pixel of the given footprint (meters) on a
// hit, seen along dir: its UV extent in texels, widened by the slant.
fn lod(h: Hit, width: f32, dir: vec3<f32>) -> f32 {
    let slant = max(abs(dot(h.face, dir)), 0.2);
    return max(log2(width * h.uv_per_m * u.params.w / slant), 0.0);
}

// keeps reports whether a cutout's candidate hit is solid there: its
// texture's alpha at or above the cutoff, and inside a lace's pattern.
fn keeps(x: RayIntersection, dir: vec3<f32>) -> bool {
    let h = hit_of(x, dir);
    let mat = h.rec.material;
    let width = footprint(x.t);
    let a = textureSampleLevel(albedo_tex, albedo_sampler, h.uv, h.rec.albedo_layer, lod(h, width, dir)).a;
    if (a < mat.params.x) {
        return false;
    }
    if (mat.grain.w > 1.5 && mat.grain.w < 2.5) {
        // Meshes carry UVs with v flipped (VertexStride). fine is the
        // pixel's extent across the trim, as the raster shader's
        // fwidth(uv.y).
        let fine = width * h.uv_per_m / max(abs(dot(h.face, dir)), 0.2);
        return lace(vec2<f32>(h.uv.x, 1.0 - h.uv.y), mat.grain.y, fine) > 0.0;
    }
    return true;
}

// fringe_alpha is a fringed cutout's opacity at a candidate hit: its
// texel's alpha where it is fringe (below the cutoff, down to the floor),
// else 0 (solid there, which the solid query takes, or clear).
fn fringe_alpha(x: RayIntersection, dir: vec3<f32>) -> f32 {
    let h = hit_of(x, dir);
    let mat = h.rec.material;
    let a = textureSampleLevel(albedo_tex, albedo_sampler, h.uv, h.rec.albedo_layer, lod(h, footprint(x.t), dir)).a;
    if (a >= mat.params.x || a < mat.extra.x) {
        return 0.0;
    }
    return a;
}

// is_fringed reports whether a record is a fringed cutout's.
fn is_fringed(rec: MeshRecord) -> bool {
    return rec.material.extra.x > 0.0 && rec.material.params.x > 0.0;
}

// sheer_alpha is a sheer layer's opacity seen along dir (as light() has
// it).
fn sheer_alpha(x: RayIntersection, dir: vec3<f32>) -> f32 {
    let h = hit_of(x, dir);
    let a0 = h.rec.material.grain.z;
    let cosv = max(abs(dot(h.normal, dir)), 0.05);
    return 1.0 - pow(1.0 - a0, 1.0 / cosv);
}

// key_visibility is how much of the key light reaches a hit: none past
// something solid, and through sheer layers what they let through.
fn key_visibility(h: Hit, key: vec3<f32>, t: f32) -> f32 {
    // From the lifted point, and a little off the surface (by about a
    // pixel's footprint), so a facet doesn't shadow itself.
    let o = h.lifted + h.face * (0.0005 + footprint(t));
    var rq: ray_query;
    // Any solid hit will do: the first ends the search (0x4).
    rayQueryInitialize(&rq, scene, RayDesc(0x4u, MASK_OPAQUE | MASK_CUTOUT | MASK_SHEER, 0.0, u.params.z, o, key));
    var through = 1.0;
    loop {
        if (!rayQueryProceed(&rq)) {
            break;
        }
        let c = rayQueryGetCandidateIntersection(&rq);
        let rec = records[c.instance_custom_data];
        if (rec.material.grain.z > 0.0) {
            // Sheer: dimmed, and on through it.
            through *= 1.0 - sheer_alpha(c, key);
        } else if (is_fringed(rec) && !keeps(c, key)) {
            // A fringe: dimmed by its alpha.
            through *= 1.0 - fringe_alpha(c, key);
        } else if (keeps(c, key)) {
            rayQueryConfirmIntersection(&rq);
        }
    }
    if (rayQueryGetCommittedIntersection(&rq).kind == RAY_QUERY_INTERSECTION_TRIANGLE) {
        return 0.0;
    }
    return through;
}

// shade lights a hit seen along dir from distance t.
fn shade(hit: Hit, dir: vec3<f32>, t: f32) -> vec4<f32> {
    var h = hit;
    let mat = h.rec.material;
    let width = footprint(t);
    let level = lod(h, width, dir);
    let texel = textureSampleLevel(albedo_tex, albedo_sampler, h.uv, h.rec.albedo_layer, level);
    let surf = textureSampleLevel(surface_tex, albedo_sampler, h.uv, h.rec.surface_layer, level);
    var crease = 1.0;
    let slant = max(abs(dot(h.face, dir)), 0.2);
    if (mat.grain.x > 0.0) {
        // The pixel on the surface, as the raster shader measures it with
        // screen derivatives: its size, in meters and in grain cells, and
        // the fold phase's change across it.
        let px = width / slant;
        let du = length(h.grad_u) * px;
        let dv = length(h.grad_v) * px;
        let gs = grain(mat, h.uv, max(du, dv) * mat.grain.y, px, du);
        crease = gs.crease;
        // The bump: the height's gradient along the surface, by central
        // differences a pixel apart, tilts the normal. It is taken on the
        // front face's normal, as the raster shader does, before the
        // flip.
        let su = max(du, 1e-7) * 0.5;
        let sv = max(dv, 1e-7) * 0.5;
        let dhdu = (grain(mat, h.uv + vec2<f32>(su, 0.0), max(du, dv) * mat.grain.y, px, du).height - grain(mat, h.uv - vec2<f32>(su, 0.0), max(du, dv) * mat.grain.y, px, du).height) / (2.0 * su);
        let dhdv = (grain(mat, h.uv + vec2<f32>(0.0, sv), max(du, dv) * mat.grain.y, px, du).height - grain(mat, h.uv - vec2<f32>(0.0, sv), max(du, dv) * mat.grain.y, px, du).height) / (2.0 * sv);
        let sg = dhdu * h.grad_u + dhdv * h.grad_v;
        h.normal = normalize(h.normal - select(1.0, -1.0, h.back) * sg);
    }
    if (mat.grain.w > 1.5 && mat.grain.w < 2.5) {
        // Lace: its net is lighter work than its solid parts.
        crease = max(lace(vec2<f32>(h.uv.x, 1.0 - h.uv.y), mat.grain.y, width * h.uv_per_m / slant), 0.0);
    }
    let albedo = texel.rgb * mat.tint.rgb * crease;
    let key = normalize(u.key_dir.xyz);
    if (is_hair(mat)) {
        // The strands run along v: the UV gradient, in the surface.
        var st = h.grad_v - h.normal * dot(h.grad_v, h.normal);
        st = st / max(length(st), 1e-12);
        var hv = 1.0;
        if (dot(h.normal, key) > -0.2) {
            hv = key_visibility(h, key, t);
        }
        return hair_light(mat, albedo, h.normal, st, -dir, key, normalize(u.fill_dir.xyz), hv);
    }
    // Wrapped diffuse lights a surface a little past its terminator,
    // where the key's ray would find the surface itself: the shadow fades
    // in across that band rather than cutting it off.
    // (By the smooth normal: the facets' would show them.)
    let facing = dot(h.normal, key);
    var vis = 1.0;
    if (facing > -0.2) {
        vis = mix(1.0, key_visibility(h, key, t), smoothstep(-0.2, 0.1, facing));
    }
    return light(mat, albedo, h.normal, -dir, key, normalize(u.fill_dir.xyz), surf.r, surf.g, vis);
}

// Layer is a sheer layer a ray passed: where, to sort them, and the
// intersection, to shade it.
struct Layer {
    t: f32,
    x: RayIntersection,
};

@fragment
fn fs_main(@builtin(position) frag: vec4<f32>) -> @location(0) vec4<f32> {
    let s = (frag.xy - u.viewport.xy) / u.viewport.zw;
    let ndc = vec2<f32>(s.x * 2.0 - 1.0, 1.0 - s.y * 2.0);
    let tn = u.eye.w;
    let dir = normalize(-u.back.xyz + u.right.xyz * (ndc.x * tn * u.right.w) + u.up.xyz * (ndc.y * tn));
    let near = u.params.y;

    // The nearest solid surface: opaque, or a cutout where it is solid.
    var rq: ray_query;
    rayQueryInitialize(&rq, scene, RayDesc(0u, MASK_OPAQUE | MASK_CUTOUT | MASK_OPAQUE_UNSHADOWING | MASK_CUTOUT_UNSHADOWING, near, u.params.z, u.eye.xyz, dir));
    loop {
        if (!rayQueryProceed(&rq)) {
            break;
        }
        let c = rayQueryGetCandidateIntersection(&rq);
        if (keeps(c, dir)) {
            rayQueryConfirmIntersection(&rq);
        }
    }
    let x = rayQueryGetCommittedIntersection(&rq);
    let solid = x.kind == RAY_QUERY_INTERSECTION_TRIANGLE;
    var far = u.params.z;
    if (solid) {
        far = x.t;
    }

    // The sheer layers in front of it, nearest first.
    var layers: array<Layer, MAX_LAYERS>;
    var n = 0;
    var sq: ray_query;
    rayQueryInitialize(&sq, scene, RayDesc(0u, MASK_SHEER | MASK_SHEER_UNSHADOWING, near, far, u.eye.xyz, dir));
    loop {
        if (!rayQueryProceed(&sq)) {
            break;
        }
        let c = rayQueryGetCandidateIntersection(&sq);
        // A fringed cutout is a layer only where it is fringe.
        if (is_fringed(records[c.instance_custom_data]) && fringe_alpha(c, dir) <= 0.0) {
            continue;
        }
        // Insert it in order; past the nearest MAX_LAYERS it is dropped.
        var k = min(n, MAX_LAYERS - 1);
        if (n == MAX_LAYERS && c.t >= layers[k].t) {
            continue;
        }
        while (k > 0 && layers[k - 1].t > c.t) {
            layers[k] = layers[k - 1];
            k -= 1;
        }
        layers[k] = Layer(c.t, c);
        n = min(n + 1, MAX_LAYERS);
    }
    if (!solid && n == 0) {
        discard; // the clear colour shows
    }

    // Front to back: each layer's light (premultiplied), then what it
    // lets through of the rest.
    var lit = vec3<f32>(0.0);
    var through = 1.0;
    for (var i = 0; i < n; i++) {
        let lh = hit_of(layers[i].x, dir);
        var c = shade(lh, dir, layers[i].t);
        if (is_fringed(lh.rec)) {
            // Opaque where solid: the fringe's alpha makes it a layer.
            let a = fringe_alpha(layers[i].x, dir);
            c = vec4<f32>(c.rgb * a, a);
        }
        lit += through * c.rgb;
        through *= 1.0 - c.a;
    }
    if (solid) {
        let c = shade(hit_of(x, dir), dir, x.t);
        lit += through * c.rgb / c.a;
    } else {
        lit += through * BACKGROUND;
    }
    if (u.params.x > 0.5) {
        lit = pow(lit, vec3<f32>(1.0 / 2.2));
    }
    return vec4<f32>(lit, 1.0);
}
