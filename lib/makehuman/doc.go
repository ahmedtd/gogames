// Package makehuman loads the MakeHuman 1.x CC0 assets (the hm08 base mesh,
// morph targets, and the default skeleton with its skin weights) and builds
// posed meshes from them.
//
// Only the assets are used. MakeHuman's program code is AGPL and nothing here
// is translated from it; the target-blending rules in macro.go are worked out
// from the asset file naming.
//
// Coordinates are converted on load to meters, with +Y up, the body facing +Z,
// and the body's left at +X. The base mesh is not grounded: shift by the
// lowest vertex to stand it on y = 0.
//
// The assets are vendored in data/third_party/makehuman/data (Git LFS):
// DataDir names it within the repository's data directory, and
// FindDataDir locates it for tests. LoadModifiers reads MakeHuman's slider set, and
// Modifiers.Targets turns slider values into target weights for Model.Morph.
// LoadProxy reads separate meshes fitted to the body, such as the eyes
// (EyesPath), and Proxy.Fit places them on a morphed body.
//
// Posing: a Pose holds per-bone rotations; Skeleton.Solve turns it into bone
// transforms, Skeleton.Skin applies them to the body and Proxy.FitPosed to
// a proxy. Skeleton.Rotate turns one bone, and Skeleton.SolveLimb poses an
// arm or leg (Skeleton.Limbs) by two-bone IK. Skeleton.Limits resolves our
// anatomical joint limit table for a body: Limits clamps poses, and
// SetAngles poses a joint by its anatomical angles.
package makehuman
