// Materials shared by the backends: their parameters, procedural grain
// heights, lace and lighting.
// Go joins this to a backend's entry points (shaders.go).

struct Material {
    tint: vec4<f32>,
    // x: alpha cutoff, y: diffuse wrap, z: specular strength, w: shininess.
    params: vec4<f32>,
    // x: grain strength (0: smooth), y: grain cells per UV unit,
    // z: a sheer material's opacity seen straight on (0: opaque),
    // w: the grain: 0 leather's pebbles, 1 a plain weave; 2 is lace, with
    // y its pattern's repeat along the edge as a fraction of its width;
    // 3 a cord's twisted strands; 4 gathered folds, with the UVs a fold
    // phase and depth (clothing.FoldDepthUV) and y the fold spacing in
    // meters; 5 hair (hair_light).
    grain: vec4<f32>,
    // x: the fringe's alpha floor (0: no fringe), y: hair's lobe shift.
    extra: vec4<f32>,
};

// MeshRecord is a mesh's material and where its data is: its first
// vertex and index in the shared buffers, and its layers of the albedo
// and surface texture arrays (0: white, and no paint).
struct MeshRecord {
    material: Material,
    first_vertex: u32,
    first_index: u32,
    albedo_layer: u32,
    surface_layer: u32,
};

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

// weave is a plain weave's height in [0, 1]: in each cell the warp (along
// v) or the weft (along u) is on top, alternating like a checkerboard,
// each a rounded thread. Threads are uneven, as spun yarn is: each is
// thicker or thinner, and swells and thins along its length (slubs).
fn weave(p: vec2<f32>) -> f32 {
    let i = vec2<i32>(floor(p));
    let f = fract(p);
    // Along a thread, a slub every few cells, eased between cells.
    let along = vec2<f32>(p.y / 5.0, p.x / 5.0);
    let a0 = vec2<i32>(floor(along));
    let t = fract(along);
    let s = t * t * (3.0 - 2.0 * t);
    let warpSlub = mix(hash2(vec2<i32>(i.x, a0.x), 3u), hash2(vec2<i32>(i.x, a0.x + 1), 3u), s.x);
    let weftSlub = mix(hash2(vec2<i32>(a0.y, i.y), 4u), hash2(vec2<i32>(a0.y + 1, i.y), 4u), s.y);
    let warp = sin(3.14159265 * f.x) * (0.55 + 0.25 * hash2(vec2<i32>(i.x, 0), 1u) + 0.2 * warpSlub);
    let weft = sin(3.14159265 * f.y) * (0.55 + 0.25 * hash2(vec2<i32>(0, i.y), 2u) + 0.2 * weftSlub);
    return select(weft, warp, ((i.x + i.y) & 1) == 0);
}

// folds is gathered cloth's height across its folds, in [0, 1], at phase
// p in folds: rounded crests, narrower troughs (clothing.foldShape).
fn folds(p: f32) -> f32 {
    let c = 0.5 + 0.5 * cos(6.2831853 * p);
    return pow(c, 0.6);
}

// twist is a three-strand cord's surface as a height in [0, 1]: p.x runs
// along it in cord widths, p.y once around it. Each strand is a helix,
// rounded across, with a dark groove between strands.
fn twist(p: vec2<f32>) -> f32 {
    let phase = fract(p.x * 1.2 + p.y * 3.0);
    return pow(sin(3.14159265 * phase), 0.5);
}

// lace is how a lace trim covers p (x: pattern repeats along the edge, y:
// 0 on the cloth to 1 at its scalloped edge; repeat is a repeat's length
// in widths), fine how much of the width a pixel covers: 0 for a hole, 1
// for solid lace, between for the net, which reads as lighter work. The
// net's holes close up as they shrink towards a pixel, as they would only
// shimmer.
fn lace(p: vec2<f32>, repeat: f32, fine: f32) -> f32 {
    let f = fract(p.x);
    let y = p.y;
    // Scallops, and a rim along them.
    let edge = 0.86 + 0.14 * sin(3.14159265 * f);
    if (y > edge) {
        return 0.0;
    }
    // The header, sewn to the cloth, with a row of small eyelets.
    let x = (f - 0.5) * repeat;
    if (y < 0.24) {
        let e = vec2<f32>(fract(p.x * 3.0) - 0.5, (y - 0.17) * 3.0 / repeat);
        if (length(e) < 0.18 && fine < 0.02) {
            return 0.0;
        }
        return 1.0;
    }
    if (y > edge - 0.05) {
        return 1.0;
    }
    // A flower in each repeat: a ring of thread round a solid centre,
    // with petals out to the scallop.
    let c = vec2<f32>(x, y - 0.54);
    let d = length(c);
    let a = atan2(c.y, c.x);
    let petal = 0.17 + 0.04 * cos(6.0 * a);
    if (d < 0.05 || abs(d - petal) < 0.03) {
        return 1.0;
    }
    // A diagonal net everywhere else.
    let cell = 0.07;
    let q = vec2<f32>(x + y, x - y) / cell;
    let g = abs(fract(q) - 0.5);
    let open = 1.0 - smoothstep(0.012, 0.03, fine);
    if (min(g.x, g.y) * cell < 0.012 || open <= 0.0) {
        return 0.85;
    }
    return 0.0;
}

// GrainSample is a material's grain at a point: its height in meters,
// faded, for the bump, and the shade of its creases and troughs (a factor
// on the albedo).
struct GrainSample {
    height: f32,
    crease: f32,
};

// grain is mat's grain (mat.grain.x > 0) at uv, for a pixel spanning
// cells grain cells (the most along either axis) and px meters of the
// surface, across which the fold phase (u) changes by phase_px. Grain
// fades where its cells shrink below a pixel, which would only shimmer.
fn grain(mat: Material, uv: vec2<f32>, cells: f32, px: f32, phase_px: f32) -> GrainSample {
    let g = uv * mat.grain.y;
    var fade = 1.0 - smoothstep(0.25, 0.7, cells);
    var h = pebbles(g);
    if (mat.grain.w > 2.5) {
        h = twist(g);
    } else if (mat.grain.w > 0.5) {
        // A weave is a regular grid: it beats with the pixels (moire)
        // well before its threads shrink to one, so it fades sooner.
        // The pixel's size is measured on the body, in thread pitches, as
        // UV derivatives jump between triangles and would fade it in
        // patches. (UV is about 0.62 units a meter.)
        let pitch = 1.0 / (mat.grain.y * 0.62);
        fade = 1.0 - smoothstep(0.15, 0.4, px / pitch);
        h = weave(g);
    }
    // Heights in meters: the grain is a fraction of a millimeter deep.
    var hm = h * mat.grain.x * 0.0004 * fade;
    var foldDepth = 0.0;
    if (mat.grain.w > 3.5) {
        // Folds: u is the phase in folds, v (flipped: see VertexStride)
        // the depth in centimeters. They fade where a fold shrinks to a
        // few pixels, measured on the body (the phase's derivatives jump
        // between triangles), and in a triangle whose corners took their
        // phase from different gathered edges, where it runs far faster
        // than folds do.
        foldDepth = max(1.0 - uv.y, 0.0) / 100.0;
        fade = (1.0 - smoothstep(0.12, 0.3, px / mat.grain.y)) * (1.0 - smoothstep(1.5, 3.0, phase_px * mat.grain.y / px));
        h = folds(uv.x);
        hm = 0.7 * h * foldDepth * fade;
    }
    // A weave's gaps between threads are dark; pebbles only shade.
    // Faded, the grain keeps its mean shade (h is about 0.45 on average),
    // so the cloth's tone doesn't change with distance.
    let deep = select(0.25, 0.45, mat.grain.w > 0.5 && mat.grain.w < 2.5);
    var crease = 1.0 - deep + deep * mix(0.45, h, fade);
    if (mat.grain.w > 3.5) {
        // A fold's trough is in its neighbours' shadow.
        let shade = 0.4 * clamp(foldDepth / 0.004, 0.0, 1.0);
        crease = 1.0 - shade * (1.0 - mix(0.6, h, fade));
    }
    return GrainSample(hm, crease);
}

// light shades a surface point of albedo (linear, the texture times the
// tint and any grain's shading) with normal n facing the viewer along v,
// lit by the key and fill lights (unit directions towards them), a sky
// and its surroundings. cover is body paint's coverage, gloss_cover its
// gloss times coverage. key_vis is how much of the key light reaches the
// point (1 unshadowed). The result is premultiplied: its alpha is a
// sheer material's opacity at this slant, and its colour the light that
// leaves it, its shine on top of what shows through.
fn light(mat: Material, albedo: vec3<f32>, n: vec3<f32>, v: vec3<f32>, key: vec3<f32>, fill: vec3<f32>, cover: f32, gloss_cover: f32, key_vis: f32) -> vec4<f32> {
    // Body paint, already in the albedo, is a film on the skin: light
    // scatters less under it, and its gloss sets the highlight, from a
    // broad faint sheen (matte) to a tight bright one (wet).
    let gloss = min(gloss_cover / max(cover, 0.004), 1.0);
    let spec = mix(mat.params.z, mix(0.03, 0.7, gloss * gloss), cover);
    let shininess = mix(mat.params.w, mix(8.0, 90.0, gloss), cover);

    // Wrapped diffuse softens the terminator, a cheap stand-in for
    // subsurface scattering.
    let wrap = mix(mat.params.y, 0.12, cover);
    let dk = key_vis * max((dot(n, key) + wrap) / (1.0 + wrap), 0.0);
    let df = max((dot(n, fill) + wrap) / (1.0 + wrap), 0.0);
    let sky = mix(vec3<f32>(0.10, 0.09, 0.08), vec3<f32>(0.22, 0.24, 0.28), n.y * 0.5 + 0.5);
    let c = albedo * (sky + 0.95 * dk * vec3<f32>(1.0, 0.96, 0.90) + 0.30 * df * vec3<f32>(0.80, 0.88, 1.0));

    let h = normalize(key + v);
    var shine = key_vis * spec * pow(max(dot(n, h), 0.0), shininess) * vec3<f32>(1.0, 0.97, 0.92);
    shine = shine + 0.10 * pow(1.0 - max(dot(n, v), 0.0), 3.0) * vec3<f32>(0.75, 0.80, 0.90);
    // Glossy paint also mirrors its surroundings, most at a slant
    // (Fresnel): the sky above, the floor's dimness below, and the key
    // light as a broad softbox.
    let ndv = max(dot(n, v), 0.0);
    let refl = reflect(-v, n);
    var env = mix(vec3<f32>(0.06, 0.055, 0.05), vec3<f32>(0.55, 0.58, 0.65), smoothstep(-0.3, 0.7, refl.y));
    env = env + 2.5 * pow(max(dot(refl, key), 0.0), 6.0) * vec3<f32>(1.0, 0.97, 0.92);
    shine = shine + cover * gloss * (0.06 + 0.6 * pow(1.0 - ndv, 5.0)) * env;

    // A sheer layer lets through (1 - a0) of the light seen straight on,
    // and that to the power 1/cos(angle) at a slant, as the path through
    // it grows: opaque at grazing angles. Its shine sits on top whatever
    // shows through, so the output is premultiplied.
    var alpha = 1.0;
    if (mat.grain.z > 0.0) {
        let cosv = max(abs(dot(n, v)), 0.05);
        alpha = 1.0 - pow(1.0 - mat.grain.z, 1.0 / cosv);
    }
    return vec4<f32>((c + shine / alpha) * alpha, alpha);
}

// is_hair reports whether mat shades as hair (GrainHair).
fn is_hair(mat: Material) -> bool {
    return mat.grain.w > 4.5 && mat.grain.w < 5.5;
}

// strand_spec is one Kajiya-Kay lobe: the highlight of strands along t
// (unit), for the half vector h, at an exponent.
fn strand_spec(t: vec3<f32>, h: vec3<f32>, exponent: f32) -> f32 {
    let th = dot(t, h);
    let sin_th = sqrt(max(1.0 - th * th, 0.0));
    return pow(sin_th, exponent);
}

// hair_light shades hair (GrainHair) of albedo with normal n, strands
// along t (unit, in the surface), seen along v and lit as light() lights
// a surface: wrapped diffuse from the key, the fill and the sky, and a
// highlight across the strands in two lobes (Scheuermann, "Hair Rendering
// and Shading", 2004): a white one, tight, its strands tilted towards the
// root by the shift, and one tinted with the albedo, broader, tilted the
// other way. It is opaque (alpha 1).
fn hair_light(mat: Material, albedo: vec3<f32>, n: vec3<f32>, t: vec3<f32>, v: vec3<f32>, key: vec3<f32>, fill: vec3<f32>, key_vis: f32) -> vec4<f32> {
    let wrap = mat.params.y;
    let nk = dot(n, key);
    let dk = key_vis * max((nk + wrap) / (1.0 + wrap), 0.0);
    let df = max((dot(n, fill) + wrap) / (1.0 + wrap), 0.0);
    let sky = mix(vec3<f32>(0.10, 0.09, 0.08), vec3<f32>(0.22, 0.24, 0.28), n.y * 0.5 + 0.5);
    let c = albedo * (sky + 0.95 * dk * vec3<f32>(1.0, 0.96, 0.90) + 0.30 * df * vec3<f32>(0.80, 0.88, 1.0));

    let h = normalize(key + v);
    let shift = mat.extra.y;
    let t1 = normalize(t + n * shift);
    let t2 = normalize(t - n * (1.5 * shift));
    // Lit strands only: the highlight fades past the terminator.
    let lit = key_vis * smoothstep(-0.1, 0.3, nk);
    let tint = albedo / max(max(albedo.r, max(albedo.g, albedo.b)), 0.02);
    let s1 = mat.params.z * strand_spec(t1, h, mat.params.w);
    let s2 = 0.5 * mat.params.z * strand_spec(t2, h, 0.25 * mat.params.w);
    let shine = lit * (s1 * vec3<f32>(1.0, 0.97, 0.92) + s2 * tint * vec3<f32>(1.0, 0.97, 0.92));
    return vec4<f32>(c + shine, 1.0);
}
