# Animation: keys by the artist, in-betweens by physics

The artist poses the body at a few key times on a timeline. The library
makes the poses between them, as a body of this shape, mass and strength
would move to hit those poses: within the joints' limits, with the
effort its muscles can give, and with its feet pushing on the floor
rather than sliding over it. The artist plays the result back, sees
where it is implausible (the timeline marks frames that need more
strength than the body has), and adds or moves keys there. As with
garments, the tool takes the drudgery, and the artist keeps every
decision.

The viewer gets a fifth mode, **Animate**, beside BodyParams, Pose, View
and Garment.

## What exists

- `lib/makehuman`: the rig, joint limits for every bone (ball joints
  with two swing ranges and a twist, hinges), a pose as each bone's
  rotation from its parent, `Limits.Angles` and `SetAngles` between a
  rotation and its joint angles, and IK for a limb.
- `lib/ragdoll`: 16 parts (pelvis, abdomen, chest, head, and each side's
  upper arm, forearm, hand, thigh, shin and foot) fitted to the body as
  capsules, with de Leva's mass fractions and the capsules' inertias,
  and the mapping between part rotations and bone transforms.
- `lib/physics`: rigid bodies, joints with limits and drives (motors),
  capsule and floor contacts with friction.
- The viewer's Pose mode: the skeleton tree, joint-angle sliders,
  dragging bones with IK for hands and feet, preset poses. The soft
  tissue (`lib/jiggle`) and the drapes (`lib/cloth`) follow whatever the
  body does, so they play along with an animation for free.
- `lib/figure`: a figure posed by bone transforms each frame.

Missing: anything with time in it, and muscle strength.

## The approach

Two ways to fill in between keys with physics:

1. **Simulate forwards**: a ragdoll whose joint motors chase an
   interpolation of the keys, with their torque capped by strength.
   This is how physics-based characters work in games, but it misses
   the keys (the artist's poses come out approximately, or not at all),
   it needs a balance controller or the body falls, and a small change
   to one key can change everything after it.
2. **Optimize the whole motion** ("spacetime constraints", Witkin and
   Kass 1988, and its descendants): solve for the trajectory of every
   joint between the keys that takes the least muscle effort, given
   that it must pass through the keys, stay within the joint limits,
   and obey the equations of motion, with the floor pushing only where
   a foot is planted, only upwards, and within friction.

We take (2). The keys are hit exactly, the result doesn't depend on a
controller's tuning, an edit changes only the motion near it, and the
same model that solves the motion also says how plausible it is. What
"implausible" means falls out of the solve: a frame where a joint needs
more torque than its muscles have, or where the body needs a push from
a floor it isn't touching.

### The body model

Solved on the ragdoll's 16 parts, not on all of the rig's bones:

- **Degrees of freedom**: the pelvis's position and rotation (6), and
  each joint's angles in its limit's frame: three for a ball joint,
  one for a hinge (the elbows and knees). About 40 a frame.
- **Mass and inertia**: each part's capsule, its mass the body's mass
  times de Leva's fraction. The body's mass comes from the skin's
  volume at about 1010 kg/m³, so a heavier body shape is heavier.
- **Strength**: each joint's peak torque for each way it turns (a knee
  extends harder than it flexes). The joints' proportions come from
  published adult tables, adjusted by the Gender and Age macros; their
  overall scale is set by a lift, which is easier to judge than torques
  in newton metres. The body's **Strength** (a BodyParams slider) is the
  heaviest bar it can clean and press: lift from the floor to the
  shoulders, then press overhead. The default woman is reasonably fit
  and presses 36 kg (80 lb); the default man about 1.5 times as much,
  and Muscle and Weight move the default from there. The scale is
  calibrated with the solver itself: a stock clean-and-press animation
  (step 3 makes it with this tool) is solved holding that bar, and the
  strength is scaled until its hardest frame takes exactly the body's
  all (an effort of 1). Until the solver exists, a static stand-in
  holds the bar at the lift's three hardest positions (the bar at the
  shins, at the shoulders, and locked out overhead). Effort at a joint
  is its torque over its peak; over 1 is more than the body can do.
- **Loads**: a mass held in a hand or both (the bar, a bucket, a sword)
  is part of the model for the frames it is held, so carrying is
  harder than walking. The calibration needs it, and it is a track on
  the timeline like the contacts.
- **Limp joints**: a joint group's strength can be turned down over a
  span of frames, to nothing for a broken leg or an unconscious body.
  The solve then has no torque to move it: it swings and drags as its
  parent moves it, under gravity and its own inertia, and keys on it
  are ignored there. This is a track on the timeline too (see "Partly
  ragdolled", below, for the same in a running game).
- **The rest of the rig**: the spine's, neck's and limbs' twist bones
  share their part's rotation as the ragdoll already shares it, and the
  fingers, toes, face and jaw are interpolated from the keys (they have
  too little mass to matter). The soft tissue and drapes are simulated
  on top of the result, as now.

### The motion

- **Frames**: a fixed rate, 30 a second. Keys sit on frames.
- **Keys**: a key is a pose at a frame for some of the body: the root's
  position and heading, and joint angles for the bone groups it keys
  (the whole body, or say only the arms, the left leg, the head). Each
  joint's motion is then a curve through the keys that set it, as each
  channel is in an animation package: an arm keyed at frames 0 and 30
  and a leg keyed at 0, 10, 20 and 30 move on their own schedules.
- **A key's motion**: a key is a pose to pass through, not a pose to
  stop in. Auto (the default) keeps the joints moving through it, but a
  joint that turns back there stops at it, so the keyed pose is the
  extreme of its move and never overshot. Pass keeps every joint moving,
  a joint turning back going on a little past the pose first: a pose
  mid-swing, say in a sword stroke. Stop brings the joints the key sets
  to rest there; two Stop keys with one pose hold it. In the solve (step
  3) Auto and Pass keys fix only the pose, and the solve chooses the
  speed through it; a Stop key also fixes the speed at zero.
- **Loops**: an animation may be a cycle (a walk, an idle), its last
  frame running on into its first with the curves joined smoothly
  across the seam. A cycle may travel (a walk): its travel is how far
  the root goes in a round, each round starting where the last ended,
  and the game player carries the place on from round to round.
- **Keys are soft.** A key pulls the body to its pose strongly, not
  absolutely: where hitting it exactly would take more than the body
  can do, the solve misses it a little. Each key has a stiffness
  (default high, or exact), and the miss is always shown: at the
  playhead on a key, the key's pose is drawn as a ghost skeleton beside
  the achieved one, and each key's diamond is coloured by how far it was
  missed (in degrees at the worst joint, and centimetres at the hands
  and feet).
- **Contacts**: per foot and per hand (for crawling, a handstand, a
  hand pushing off the floor), the frames where it is planted: its sole
  or palm on the floor, not sliding. They are proposed from the keys (a
  foot or hand near the floor and barely moving between neighbouring
  keys stays planted between them) and shown as bars under the
  timeline that the artist can drag; once edited they are the
  animation's own. A limb planted is a constraint on the motion;
  outside contacts, the body is in the air, and its centre of mass
  flies on a parabola. (Hands on walls or bars need scenery, which
  there isn't yet.)
- **The first guess**: smooth splines through the keys' joint angles
  (in the limits' angle space, which interpolates sensibly) and the
  root's position. This is also what plays until a solve is done.
- **The solve**: minimize, over every frame's correction to the
  interpolation (the root's place and each joint's angles),
  - the effort: the sum over joints and frames of (torque / peak)²,
  - the push from nowhere (what the floor can't give), heavily,
  - a little smoothness (the corrections' accelerations),
  - a pull back to the interpolation (the follow term), so that what
    the keys don't set stays as the artist's curves have it rather than
    wandering wherever effort is least,
  - each key's miss, weighted by its stiffness, and a Stop key's speed,
  - and penalties for leaving a joint's limits, and for a planted foot
    lifting, sliding or sinking into the floor,

  where the torques and floor forces come from inverse dynamics
  (recursive Newton-Euler on the 16 parts) at each frame. An exact key
  is fixed rather than weighted. Each frame's costs involve only it and
  its neighbours, so the problem is banded: Levenberg-Marquardt, with
  the Jacobian by finite differences frame by frame (in parallel) and
  the normal equations solved as a band (a loop's seam by a bordered
  solve), converges in ten or twenty steps; a five-second animation
  takes a few seconds, a re-solve after an edit, starting from the last
  solve, a fraction of one. (L-BFGS, the first plan, needs hundreds of
  steps on a problem this stiff.) The settings (Follow, Support,
  Smoothness) scale the weights.
- **Timing stays the artist's.** The solve moves the body between keys
  but never moves a key in time. It can say a span is too fast (effort
  over 1 everywhere in it); retiming is a drag on the timeline.

### Plausibility

Every frame, solved or not, gets inverse dynamics, and the timeline
shows the worst effort in each frame as a strip from green to red, with
red past 1. In the 3D view, the bones are tinted by their joints'
effort, the floor's forces are drawn as arrows at the feet, and the
centre of mass and the support area under the planted feet are drawn on
the floor. An implausible frame is where the artist adds a key: **Key
here** at the playhead takes the pose shown (the solved one) as the new
key's start, so a correction is a tweak, not a fresh pose.

### Partly ragdolled, in a game

A limp track makes a limp limb in an authored animation. In a running
game the same need (a leg broken by a hit, a body knocked out
mid-stride) has to be met live, by simulating forwards, as the
in-between solve can't: the future isn't known. `lib/figure` gets a
powered ragdoll: the ragdoll's parts simulated by `lib/physics`, each
joint's drive pulling it towards the animation's pose with at most the
joint's strength, and a limp joint's drive off. With all joints strong
it follows the animation closely (but is pushed by hits); with the legs
limp it falls, as it should, and the arms still reach. Balance on the
remaining strength (a hobble) is a controller's job, and later work;
the ragdoll and its drives exist already.

## The Animate mode

- **Timeline**, along the bottom of the 3D view: a ruler of frames and
  seconds, the playhead (drag to scrub), keys as diamonds (click to
  select, drag to retime, right-click to delete), the contact bars for
  each foot and hand, the load and limp tracks, and the effort strip.
- **Panel**: the animation (New, Load..., Save, its file and name), its
  length and rate, play, pause and loop, playback speed, the solve's
  state (interpolated, solving, solved, and its worst effort), and the
  selected key: its time, the bone groups it keys (checkboxes), its
  stiffness and how far it was missed, and the Pose mode's skeleton
  tree and joint sliders to edit it. Dragging bones in the 3D view (and the hands' and
  feet's IK handles) edits the selected key, as in the Pose mode.
- **Overlays**: the effort tint, floor forces, centre of mass and
  support area, and the selected key's ghost skeleton beside the
  achieved one, each a checkbox; the drapes and soft tissue play along.
- **Undo** and redo for key edits, as the garment editor has.

## The format

`.anim` files, JSON with a version like the garments' (format changes
bump it; no back-compatibility), in `data/animations`:

- the rate, the length in frames, a name, whether it loops, and a
  loop's travel (m a round);
- the keys: each a frame, the bone groups it keys, its motion (Auto,
  Pass, Stop), its stiffness and whether it is exact, the
  root's position and heading, and joint angles (A, B, twist in
  degrees) by bone name, as the presets are;
- the contacts, once the artist has edited them (else they are
  proposed from the keys on every solve): each a limb (foot.L, foot.R,
  hand.L, hand.R) and its span;
- the loads (a mass, the hands holding it, its span) and the limp spans
  (a bone group, a strength fraction, a span);
- the solve's settings (the weights above), defaulted.

Keys are joint angles, so they suit any body; the solved in-betweens
depend on the body's proportions and mass. The file keeps only what the
artist made. A game either solves on load for its body (seconds), or
plays a bake: the solved frames for one body, written by the viewer.
`lib/figure` gets a player: an animation's pose at a time, blended
between frames, and between two animations.

A bake (`.bake`, beside its animation, version 2) is JSON: the
animation's name, rate, looping and travel, its fingerprint (a hash of the
animation but its name: a bake of an animation since changed is
stale), the body's modifier values, the bones it turns, and a frame a
line: the body's offset and each bone's turn as a quaternion.

## Steps

1. **Keys and the timeline.** The format, partial keys by bone group,
   kinematic interpolation (the splines above), and the Animate mode:
   keys, scrubbing, playback, editing keys with the Pose mode's tools,
   load and save, undo. No physics yet; already a usable, if floaty,
   key-frame animator.
2. **Plausibility.** The body model (masses, inertias, strength, with
   the Strength slider and its static calibration, and loads), inverse
   dynamics with floor contacts, the effort strip and the overlays, on
   the interpolated motion. This alone points the artist at the frames
   that need keys.
3. **The solve.** The effort-minimizing in-betweens, in the background,
   span by span, with the interpolation as the first guess; soft keys,
   their misses and the ghost skeleton; contacts proposed from the
   keys; limp spans. Then the stock clean-and-press, made with the
   tool, and the calibration moved onto it.
4. **Contacts and flight.** Editable contact bars, hands as contacts,
   and jumps (ballistic spans) checked and solved.
5. **Playback in games.** `lib/figure`'s player, bakes, blending
   between animations, and `games/figures` playing a few; then the
   powered ragdoll with limp joints.

## Decided

- Keys are soft, with a stiffness each (exact as an option), and their
  misses are shown: the ghost skeleton and the diamonds' colours.
- Contacts are proposed from the keys, then editable.
- Keys may be partial, by bone group, from the start.
- Strength is the heaviest clean and press, 36 kg (80 lb) for the
  default, reasonably fit, woman; a BodyParams slider.
- Broken or limp limbs: limp spans in authored animations, a powered
  ragdoll in games.

## State

- [x] Keys and the timeline. `lib/anim` has the format, the bone
  groups (root, torso, head, and each side's arm, hand and leg; the
  face, toes and soft tissue have no joint frame and aren't keyed) and
  the curves: cubic Hermite per joint angle through the keys that set
  it, with Catmull-Rom tangents clamped so a key is its channel's
  extreme (no overshoot), flat at the ends, held outside the keys, and
  clamped to the joint limits; a key's motion (Auto, Pass, Stop) and
  the animation's Loops shape the curves. The root's place is offset, heading,
  pitch and roll, curved likewise. The viewer's Animate mode edits at
  the playhead (posing makes or extends the key there), with the
  timeline, playback, files and undo; `data/animations/wave.anim` is an
  example.
- [x] Plausibility. `lib/biomech` has the body model: the ragdoll's 16
  parts, their masses de Leva's shares of the skin's volume at
  1010 kg/m³ (the base body weighs 55 kg), their capsules' inertias; a
  peak torque each way about each joint axis (published adult
  proportions, a woman's by joint group a fraction of a man's), scaled
  so that the body's hardest clean-and-press position takes exactly its
  all. The three positions (the bar at the shins, at the shoulders, and
  overhead) are stood on the floor, feet flat and balanced over them,
  holding the body's Lift. The lower back limits the default woman's,
  at the pull from the floor. The neck and wrists don't set the scale:
  grip and neck strength don't limit a lift. Inverse dynamics on each
  frame: each part's motion by finite differences between frames, the
  floor's push shared among the planted sole points (four a foot,
  planted within 2 cm of the floor and slower than 0.5 m/s) within a
  friction cone, by non-negative least squares, then Newton-Euler from
  the hands and feet in. What the floor can't give is the push from
  nowhere, as an effort (1 is a tenth of the body's weight, or its
  weight 5 cm off balance). The Strength slider (BodyParams > Main) is
  the lift, the default's quarter to four times; loads (format version
  3) are masses in one hand or both over spans of frames. The viewer's
  effort strip, loads track, worst frame, and overlays (bones by effort,
  the floor's forces, the balance) work on the interpolated motion,
  worked out off the main goroutine. Hands as contacts are step 4's.
- [x] The solve. `lib/biomech`'s `SolveAnimation` (above): the
  unknowns are each frame's corrections to the interpolation, 43 a
  frame (the root's place, and each of the ragdoll's joints; the
  spine's chains share theirs). Contacts are proposed from the keys
  (`ProposeContacts`): a foot within 3 cm of the floor at a key is
  planted there, and stays planted to the next such key if it moves
  less than 3 cm between them. A planted foot's sole points carry the
  floor's push in proportion to how near the floor they are, so the
  solve can roll a foot without a jump in the forces. Limp spans (a
  group's strength scaled over frames) make the effort of a weak joint
  dear; the first guess for a limp limb is shot frame by frame to hang
  under gravity, as the interpolation is a poor start for it. The
  viewer solves in the background, a third of the cores, showing each
  step as it comes; an edit cancels and restarts it from the last
  solve. Panels: Limp (spans by group), Solve (on or off, its state and
  worst effort, the settings), and the key's Exact and Stiffness and
  its miss; the timeline's contact rows, limp bars and diamonds
  coloured by miss; the key's pose as a ghost skeleton where the solve
  misses it. Editing at a key edits the key's own pose (the ghost),
  not the solved one. Format version 4.
  The stock `data/animations/clean-and-press.anim` (made by
  `TestCleanAndPress` from its keys, stood for the viewer's default
  woman; root offsets are a body's own, so another body misses its
  keys a little) now checks the calibration: solved, holding the
  body's Lift, its hardest frame is the pull from the floor at an
  effort of 0.99, as hard as holding the start position, so the static
  calibration stands (`liftDynamics` 1). The default man and a woman
  twice as strong come within 10%.
- [x] Contacts and flight. The animation's `Contacts` (format version
  5): nil until the artist edits one on the timeline, when the proposed
  ones become its own; Propose from the keys goes back. The hands are
  contacts as the feet are: four points of each palm (the skin
  furthest out on the palm's side near the wrist, the thumb's root and
  the index and little knuckles), found from the rest body, the floor
  pushing on them within its friction cone; proposed where a hand is on
  the floor at keys, as a foot is. A span with nothing planted is a
  flight, and the solve makes it one: no push from nowhere means the
  centre of mass falls at g (TestSolveJump: a 0.53 s jump, keyed at the
  height that time takes, rises 34.5 cm of the 34.9 the parabola
  gives). The solve reports each flight (its time, rise and worst push
  from nowhere); the panel lists them, red where the keys ask for a
  flight the body can't make. The timeline's four contact rows edit
  the spans: drag an end, slide a span, draw one in a gap, right-click
  one away. `data/animations/jump.anim` is a standing jump for the
  viewer's default woman. Hands on walls and bars wait for scenery.
- [x] Playback in games. `lib/anim`'s bakes; `biomech.Model.Bake`
  from a solve; the viewer's Bake button (in Solve, once solved and
  saved) writes one beside the animation for the body shown. In
  `lib/figure`: `Motion` (a bake bound to the skeleton: each bone's turn
  blended between frames by quaternion, the offset linearly, a loop
  wrapping its seam; `SetContacts` gives it the animation's planted
  feet, which a bake doesn't carry, and `Planted` says which are planted
  at a time), `Player` (motions in turn, each faded into the
  next, and `Swap` to fade the playing one into its solve), and on a
  figure `Fits` (a bake of the animation as it is, for this body: every
  modifier and the Strength alike), `SolveMotion` and `Interpolated`.
  The stock animations have bakes for the viewer's default woman
  (`TestStockBakes` checks they are fresh, and with BIOMECH_BAKE set
  writes them). `games/figures` plays them through its rigs
  (docs/humanrig.md): the default woman's figure from the bakes, the
  others solving for their bodies in the background.
- [x] The powered ragdoll. `lib/figure`'s `Powered` (a figure's
  `Power`): the ragdoll in a `lib/physics` world of its own, on a floor,
  each joint's drive turning its part towards the playing pose (the
  targets moved on four times a step, so they turn rather than jump),
  with its torque capped about the axis it turns by what the joint's
  muscles can give there (`biomech`'s peak torques, scaled by the
  group's strength; `physics.Joint.DriveLimit`). The pelvis and the
  root's offset aren't driven: the body goes where the forces take it.
  `SetStrength` by bone group, 0 limp. The feet's capsules lie flat
  along the soles (the ragdoll's own slope up to the ankle, and a body
  stood on them rocks back onto its heels), and the world takes 120
  substeps a frame: at 40 a body stood still topples after about 3 s
  from the solver's jitter; at 120 it holds (about 8 ms a frame). Tests:
  stands 10 s at full strength, falls with the legs limp, raises an arm
  strong and can't at a twentieth of the strength. In `games/figures`,
  K (or `-limp T`) knocks the figures out, legs limp, the arms still
  holding the pose; K again stands them back up. No balance controller yet: a
  figure with weakened legs falls rather than hobbles.
- [x] Loops that travel (format 6, bakes 2): `Animation.Travel`, the
  curves, the solve (a frame's neighbour across the seam a round on) and
  the contacts proposed across it; `Motion.At` goes on by the travel each
  round, and `Player` starts a motion where the last one's rounds
  ended. The viewer's Travel slider (forward, with Loops).
- [x] A library for walking around (below): walk, run, walk-back,
  strafes, idles.

## The library

The stock animations, in `data/animations`, each with a bake for the
viewer's default woman: starting points for an artist to tune. The
walking-around ones are made by two generators in `lib/biomech`'s
gait_test.go (BIOMECH_GAITS set to a directory writes them there), each
a set of named settings: gaits (walking, running, backwards and
sideways: the feet placed through the step and the legs reaching them
by IK) and idles (standing: both feet planted, the pelvis, chest and
head moved by curves sampled every so many frames). Their tests solve
each and check it: the floor holds the body up, the keys are met, the
efforts are plausible and the planted feet don't slip.

- `wave`: a wave of the right hand, by hand.
- `clean-and-press`: the strength calibration's lift (made by
  `cleanAndPress` in `lib/biomech`, BIOMECH_CLEAN_ANIM).
- `jump`: a standing jump (`jump`, BIOMECH_JUMP_ANIM).
- `walk`: a woman's walk cycle with a little swing of the hips, 1.1 m/s
  (`walkGait` in `lib/biomech`'s gait_test.go). Eight keys
  a round: each step's contact, down, passing and up poses, looping,
  travelling 1.2 m (two steps) a round in 32 frames. The generator
  places the feet (planted where they strike, rolling from the heel onto
  the ball and off the toes, nearer one line than the hips' width, and
  swinging through) and reaches them with the legs' IK; the pelvis goes
  forward evenly, rises and falls through each step, sways out over the
  stance foot, turns with the stride and drops on the side swinging; the
  chest is held level and turned a little against the pelvis; the arms
  swing against the legs. The contacts are set. Solved for the default
  woman the keys are missed by about a degree, nothing pushes from
  nowhere, the planted feet don't slip (across the seam too), and the
  hardest frame is the calf's push-off, at about 0.6. The feet land about
  20 cm apart, centre to centre, and the arms hang out from the sides
  enough that the hands clear the hips.
- `run`: a woman's jog at 2.5 m/s (`runGait`), the
  walk's generator with a running gait: 24 frames and 2 m (two
  strides) a round, a cadence of 150 steps a minute. Each foot is down
  for 9 frames (0.3 s), striking just ahead on the heel, rolling onto
  the ball and pushing off it; then both are in the air for 3 (0.13 s),
  which the solve makes ballistic. The swinging foot kicks up behind,
  folds and swings through as the knee drives forward. The pelvis's
  heights follow a bounce: down 6 cm through the stance by half a sine,
  leaving at the 0.65 m/s the flight takes, and up 2 cm in the air (keyed
  otherwise, the solve pushed the whole take-off into the stance's last
  frame). The body leans 7° forward, the elbows are bent and swing more,
  mostly behind, and the hands are loose fists. Solved for the default
  woman the keys are missed by under 4° (the swinging foot most, in the
  air), nothing pushes from nowhere on the ground, and the planted feet
  don't slip; the hardest frames are the calves' push-off, near their
  all (0.96).
- `walk-back`: walking backwards, 0.75 m/s (`walkBackGait`): shorter
  and slower steps than forwards (two of 0.4 m a round of 32 frames).
  Each foot reaches back and lands on its toes, rolls back onto the heel
  as the body goes back over it, and leaves the floor heel last, lifted
  by the knee; the arms swing less, forward with the leg reaching back.
  Not the walk played backwards: the weight lands on the toes and the
  push is off the heel. Worst effort 0.43.
- `strafe-left` and `strafe-right`: walking sideways (`strafeGait`),
  0.84 m/s: the hips and chest turned 30° towards the way she goes, the
  feet 45°, the strides straight to the side, the head facing ahead
  (the neck and head twisted against the turn). The gait is made in the
  hips' frame (the stride 60° to their side, the feet 15°) and turned.
  Stepping across the hips' ahead, the legs cross over every other step,
  the feet's lines spread 4 cm so the crossing leg passes clear; the
  hips' side muscles work hardest, at about 0.8.
- `idle`: standing and breathing, a breath every 4 s (the back
  straightening and the shoulders lifting a little), the weight a little
  on the left foot.
- `idle-shift`: shifting the weight from foot to foot over 8 s, holding
  on each: the pelvis out over the foot (5 cm), the other hip dropping
  4° and its knee easing, the shoulders tilting a little against the
  hips; breathing.
- `idle-look`: looking about over 6 s: to the left (40°, the chest
  turning a quarter of it), back, a glance to the right and a little
  down, back; breathing.
  The idles' feet are planted throughout, turned out 7°, the knees just
  soft; their hardest effort is under 0.2.
