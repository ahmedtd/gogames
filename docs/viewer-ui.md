# The viewer's UI: modes and trees

The viewer (`tools/mhviewer`) is driven by discoverable clicks, mostly in
trees of information. Keys stay as shortcuts. This is the plan and its
state; open items are at the end.

## Layout

The tool panel at the right has six mode buttons at its top, a short
status line under them, and the mode's content below, scrolling.

- **BodyParams.** The preset (female, male) and Reset sliders, then a
  tree: a group per slider set (Main, Gender, Face, Torso, ...), its
  sections, and their sliders. A group or section with a slider off its
  baseline is marked. The Skin group also picks the skin mesh.
- **Pose.** The preset pose, joint limits, the bones shown (on in this
  mode), soft tissue swinging, the hop, the ragdoll (a checkbox), how
  the ragdoll is held (free, hung by the ankles or by the wrists,
  as `-hold`; choosing one drops the body held so) and the drapes'
  looseness. A skeleton tree selects a bone (as a click on it in
  the 3D view does); the selected bone's joint angles are sliders, and it
  can be reset. Dragging a bone in the 3D view turns it (Shift twists
  it). The wrists and ankles have handles (teal diamonds): dragging one
  moves its hand or foot by IK, the arm or leg following and the hand or
  foot keeping its pose on the forearm or shin; with Shift, it keeps its
  angle in the world instead (a planted foot stays flat). Right-click a
  bone to reset it, a handle to reset its limb.
- **View.** Turntable, eyes, garments worn, and the Front, Side and Back
  views.
- **Garment.** A tree: "Loaded Garments" (Load... and New), each loaded
  garment (worn, unload), its pieces, and each piece's regions and
  drapes. Clicking a garment edits it: the UV view opens beside the 3D
  view, and the editor keeps its undo history while another is edited.
  Clicking a piece selects it; a region selects it for the material
  tool; a drape selects it, and its panel can be opened. A garment with
  three pieces or fewer shows them open. Below the tree: the edited
  garment's file and name, undo, redo, save, mirror and fit buttons, the
  tool palette (on a drape's panel, only its tools), the current tool's
  settings, and its help. The editor's messages are in the status line.
- **Animate.** Keys on a timeline along the bottom of the 3D view
  (docs/animation.md): the animation's file (New, Load..., Save), its
  length, play, repeat, Loops (a cycle) and speed, stepping between
  keys, undo and redo; the key at the playhead (the bone groups it keys,
  its motion, Exact, its Stiffness, how far the solve misses it,
  delete) or Key here;
  the body's place (offset, heading, pitch, roll); the loads held (mass,
  hands, span); the limp spans (group, strength, span); the solve
  ("Solve the in-betweens", its state, and a Settings node with Follow,
  Support and Smoothness); the plausibility (the body's mass and lift,
  the worst frame, the playhead's, and the overlays: bones tinted by
  effort, the floor's forces, the balance, and the key's pose as a ghost
  skeleton where the solve misses it); and the Pose mode's joint
  limits, bones and skeleton tree. With the solve on, the body plays
  the solved motion. Posing the body edits the key at the playhead (its
  own pose, the ghost's, not the solved one), or makes one there from
  the pose shown, keying just the groups posed. On the timeline a click
  moves the playhead, a key (a diamond for Auto, a circle for Pass, a
  square for Stop) drags to retime it, and a right click deletes it;
  once solved, the keys are coloured by their miss (green to red at
  10° or 10 cm). Under the keys: four contact rows, the left and right
  feet, then hands (where each is planted: proposed from the keys, dim,
  until edited here; drag a span's end, slide a span, draw one in a
  gap, right-click one away), the loads' and limp spans' bars, and the
  effort strip (each frame's worst effort, green to red at the body's
  all). The Contacts panel says whether they are proposed or set, with
  Propose from the keys, and lists the solve's flights (their time in
  the air and rise; red where they take a push from nowhere).

- **Hair.** The hairstyle, eyebrows and eyelashes, each picked from
  the vendored ones or none, with their size and MakeHuman's tags; the
  colour, from swatches (black, dark brown, brown, red, blonde, grey) or
  eumelanin and pheomelanin sliders, with the albedo they make; the
  strands' highlight, on or off to compare; and Frame the head
  (docs/hair.md). The hair is fitted with the body, so it follows the
  sliders, poses and the ragdoll. Long styles, braids and ponytails
  (long01, braid01, ponytail01) are simulated with the drapes, held and
  let go as they are: `-ragdoll 2 -hold ankles` hangs the body, and the
  hair falls past the head. MakeHuman's hairstyles are to go: the
  Hair (Simulated) mode's replace them.
- **Hair (Simulated).** Our own hairstyles (docs/hairstyles.md), grown
  from the scalp with the body on the morph worker, and simulated with
  the drapes (held calm, let go in a hop, a ragdoll or hung: `-hairstyle
  long -ragdoll 3 -hold ankles`). With a style worn,
  a UV view takes the right half of the body's place, zoomed to the
  head's island: each region's mask shaded in a colour of its own (the
  painted one stronger), the crown marked, and each tie's point (a
  double ring). The panel has the style
  (picked from `data/hairstyles`, New, or none), its guides and card
  vertices counted, Save (`Save*` when edited), Revert and Save as (a
  name in `data/hairstyles`, which becomes the style's name); the tools,
  Paint, Erase, Crown and Tie, the brush's radius, Mirror, Undo and Redo
  (ctrl+Z, ctrl+Y) and Fit the head; the regions, each a colour and a
  button to paint it and Shown (hidden ones are neither grown nor
  shaded, to see under them; not saved), Add region and Remove region;
  and the painted region's name, length, colour (the swatches, or
  eumelanin and pheomelanin), scalp tint (how far the skin under it
  takes the hair's colour: 0 for body hair), volume (how much room the
  hair takes: 0 flat, 50% most hair) and cuts (planes the hair is
  cut at as it hangs at rest, each a height under the head's middle, a
  tilt and a turn, drawn about the head in the 3D view); then the ties
  (ponytails), a button to choose each, Add tie (gathering the painted
  region low on the back of the head, and taking the Tie tool) and
  Remove tie, and the chosen one's regions (a checkbox each: a region is
  in one tie at most), length (0 is tied at the head) and radius, its
  ring drawn in the 3D view. A drag on the UV view paints (shift-drag
  on the body), a right-drag erases, a middle-drag pans and the wheel
  zooms; with Crown a click places the crown, with Tie the chosen tie. A stroke is the style's
  when the button comes up, and the style regrows then; a slider's drag
  is one undo step. The highlight and Frame the head are the Hair
  mode's. Choosing a style here takes off the Hair mode's MakeHuman
  style, and choosing one there takes this off; the eyebrows and
  eyelashes stay the Hair mode's.

Loading has no native dialog (no CGO): Load... opens a file browser in
the panel, starting in the first loaded garment's folder (or
`data/garments`), with a path field. Garments load off the main
goroutine. New starts an empty garment at the first free
`untitled.garment` there; its file is written on the first save.
Unload asks again for a garment with unsaved changes. A garment's
changes conform even after another is picked for editing.

Each mode's key help is in a collapsed "Keys" node.

## Flags

`-mode` picks the starting mode (was `-tab`). `-construct` starts in the
Garment mode editing `-edit`: a worn garment (`-garment`) with that path,
else the file loaded, else a new garment there; without `-edit`, a new
untitled one. `-uvfocus` and `-panel` imply `-construct`. `-anim` starts
in the Animate mode with an animation, at `-frame`, with `-overlays`
(effort, forces, balance). `-hair style,eyebrows,eyelashes` (any may be
empty) and `-haircolor` (a swatch's name, or eumelanin,pheomelanin)
pick the hair. `-hairstyle` grows a style of ours (docs/hairstyles.md):
a name in `data/hairstyles`, such as `long`, or a file; in place of
`-hair`'s style. `-mode simhair` starts in the Hair (Simulated) mode.

## State

- [x] Tree widget in `lib/imui` (`TreeNode`, `TreePop`).
- [x] Mode buttons, BodyParams, Pose (with the skeleton tree), View.
  The skeleton tree draws a chain of single-child bones as rows at one
  level, stepping in only where the skeleton branches; the selected
  bone's angle sliders sit above it, so they stay in sight.
- [x] Garment mode: wardrobe paths, the tree, loading, per-garment
  editors, the tool palette.
- [x] Hair mode, `-hair` and `-haircolor`.
- [x] Hair (Simulated) mode and `-hairstyle`: choosing, the regions'
  length and colour, saving; painting in a UV view, the crown, regions
  added and removed, undo; scalp tint, volume, cuts and ties.
- [x] Flags and tests: the tree, loading, Worn, Unload and New are
  driven by clicks in `tools/mhviewer` tests.

Nothing is left without a home, so there is no grab-bag panel yet.
