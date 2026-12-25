# The viewer's UI: modes and trees

The viewer (`tools/mhviewer`) is driven by discoverable clicks, mostly in
trees of information. Keys stay as shortcuts. This is the plan and its
state; open items are at the end.

## Layout

The tool panel at the right has four mode buttons at its top, a short
status line under them, and the mode's content below, scrolling.

- **BodyParams.** The preset (female, male) and Reset sliders, then a
  tree: a group per slider set (Main, Gender, Face, Torso, ...), its
  sections, and their sliders. A group or section with a slider off its
  baseline is marked. The Skin group also picks the skin mesh.
- **Pose.** The preset pose, joint limits, the bones shown (on in this
  mode), soft tissue swinging, the hop, the ragdoll (a checkbox) and the
  drapes' looseness. A skeleton tree selects a bone (as a click on it in
  the 3D view does); the selected bone's joint angles are sliders, and it
  can be reset. Dragging bones in the 3D view (IK for hands and feet)
  works as before.
- **View.** Turntable, eyes, garments worn, the Front, Side and Back
  views, and a "More" node for anything without a better home.
- **Garment.** A tree: "Loaded Garments" (Load... and New), each loaded
  garment (worn, unload), its pieces, and each piece's regions and
  drapes. Clicking a garment edits it: the UV view opens beside the 3D
  view, and the editor keeps its undo history while another is edited.
  Clicking a piece selects it; a region selects it for the material
  tool; a drape selects it, and its panel can be opened. Below the tree:
  the tool palette, the tool's settings, undo, redo, save and mirror
  buttons, and the tool's help.

Loading has no native dialog (no CGO): Load... opens a file browser in
the panel, starting at `data/garments`, with a path field.

Each mode's key help is in a collapsed "Keys" node.

## Flags

`-mode` picks the starting mode (was `-tab`). `-edit` loads a garment (or
starts a new one at that path) and edits it in Garment mode;
`-construct` starts there.

## State

- [x] Tree widget in `lib/imui` (`TreeNode`, `TreePop`).
- [x] Mode buttons, BodyParams, Pose (with the skeleton tree), View.
  The skeleton tree draws a chain of single-child bones as rows at one
  level, stepping in only where the skeleton branches; the selected
  bone's angle sliders sit above it, so they stay in sight. Garment mode
  shows the old Clothing tab's content for now.
- [ ] Garment mode: wardrobe paths, the tree, loading, per-garment
  editors, the tool palette.
- [ ] Flags and tests.
