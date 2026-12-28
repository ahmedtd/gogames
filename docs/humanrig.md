# HumanRig: moving and attending

A game's figure is controlled in three layers:

1. **The body.** The skeleton posed by motions (docs/animation.md), and
   the powered ragdoll driving towards that pose when physics takes
   over (`lib/figure`).
2. **The rig** (`lib/humanrig`). It schedules the motions, the
   movement and the IK onto the skeleton: where to go, what to look at,
   how to breathe, what the hands hold. It does not navigate, and it
   does not decide anything.
3. **The AI.** The behaviour: "look for food", "talk to her",
   "surrender". It gives the rig targets.

`games/figures` is the rig's testbed. Each figure has a move target
(the ball on the floor) and a focus (the ball in the air), and both can
be dragged with the mouse.

## The rig

A `Rig` is made from a `Body`, a set of `Motions`, a place and a
heading:

- The `Body` is the skeleton, the rest mesh's joints, and the height of
  the rest soles.
- The `Motions` are the stock idle, the four gaits, `walk`,
  `strafe-left`, `walk-back` and `strafe-right`, and the `run`
  (`MotionNames`). They are bound to the body: the figure's bakes, or
  their solves.
  `SetMotion` swaps one in later, when its solve finishes.

The AI calls these:

- `MoveTo(p)` and `Stop()` set and drop the move target.
- `Focus(p)` and `Unfocus()` set and drop the focus.
- `SetPace(speed)` sets how fast she goes (m/s). 0, the default, is the
  walk's speed. Going ahead she goes up to the run's speed; strafing or
  backing up, up to that gait's own.

Each frame, `Step(dt)` gives the pose and the body's offset in the
model's frame, for `Figure.Posed`. `Place()` is where that frame now
is in the world, for `Figure.Step`. All the tuning is in `Tuning`
(`DefaultTuning`).

### Moving

The body keeps a velocity and a heading. Both change at limited rates,
so it has momentum:

- The velocity changes by at most `Accel` (1.6 m/s²).
- The heading turns at up to `TurnRate` (160°/s). That rate itself
  builds up and dies down at `TurnAccel`.

The body sets out once the target is more than `Start` (0.3 m) away. It
counts as there within `Arrive` (6 cm), and it slows to stop there at
`Decel`.

**Choosing a gait.** Going, the rig chooses the gait that leaves the
focus least far from the way the body faces. Each gait has a bias, in
degrees of looking away that it is worth:

| Gait | Bias |
|---|---|
| walk | 0 |
| strafe | 30 |
| walk-back | 50 |

The rig switches only when another gait is better by `Switch` (15°).
So:

- with the focus ahead, she walks to the target;
- with the focus behind, she turns to face it and backs up;
- with the focus to one side, she faces it and strafes.

The heading she wants is the one that sends the chosen gait at the
target. Her velocity goes the way the gait goes from where she faces
now, bent at most 20° towards the target. It slows by the cosine of how
far that is off. So she arcs round as she turns, rather than turning on
the spot.

**Turning to the focus.** Standing, she turns to face the focus once it
is more than `TurnToFocus` (75°) off. She stops turning within `Faced`
(5°). On the spot she turns at most `TurnInPlace` (100°/s), slower than
going, so her feet can step round (below).

**Blending the motions.** The motions are mixed from her velocity in
her own frame:

- **The gaits.** The two gaits either side of the way she goes are
  blended by angle (smoothstepped), so a diagonal is half a walk and
  half a strafe. Every gait is 32 frames with the left foot striking at
  0, so they share one phase.
- **In place.** Each gait plays in place: its offset minus its travel
  so far. The rig moves the body itself.
- **Running.** Faster than the walk, the walk's share blends into the
  run, by as much as makes up the speed: at the run's speed (2.5 m/s),
  going ahead is all run. The run strikes the left foot at 0 and the
  right at half a round, like the gaits, so it shares their phase; its
  round (0.8 s) blends with the walk's (1.07 s). Only the walk runs:
  the pace caps a strafe or backing up at its own speed.
- **The idle.** The gaits' blend is then mixed with the idle by speed
  over the gaits' speed. The cycle keeps its cadence, so slower walking
  is shorter steps.
- **The idle's time.** The idle has its own clock.

### Attending

The rig turns the body on top of the pose the motions give, in tiers.
Each tier closes on its aim with its own time constant and top speed,
and each starts from where it was:

| Tier | Turns | Reach | Time constant | Top speed |
|---|---|---|---|---|
| eyes | `eye.L`, `eye.R`, each aimed on its own | ±35° yaw, ±25° pitch | 25 ms | 900°/s |
| head | `neck01` 0.4, `head` 0.6 | ±65° yaw, 35° up, 45° down | 0.18 s | 300°/s |
| torso | `spine03`/`02`/`01`, 0.25/0.35/0.4 | ±30° | 0.45 s | 100°/s |
| body | the heading (above) | | | |

- **The head** aims at the focus, less whatever the torso has turned.
- **The torso** takes the part beyond the head's easy reach,
  `HeadEasy` (45°).
- **The eyes** take what is left, from where the head has got to.
  Since they are quick, they lead: after 0.1 s on a focus 60° to the
  left, the eyes have turned and the head is still on its way.
- **Past all three**, the body turns.

`Attention()` reports each tier's turn, and `Off`, how far the eyes'
aim is from the focus.

### The feet

The motions alone slide the feet. As she turns, the planted foot swings
round with the body. As the gaits and the idle blend, at a start, a
stop or low speed, the blend glides the feet between the motions'
places. So the rig holds the planted feet (`LockFeet`), between the
motion pose and attending:

- **When a foot is planted** comes from the motions' contacts (their
  animations', put on each `figure.Motion` by `SetContacts`). Going, it
  is the heavier blended gait's at the phase, the run's when the walk
  is mostly running (with its flights, both feet up); nearly still, the
  idle's (both feet).
- **A held foot** is the motion's foot, moved on the floor and turned
  about the up axis, so that the ball of the foot (the head of
  `toe3-1`) stays where it was planted, and so does its yaw. Its height
  and its roll are still the motion's, so the heel still rises. The leg
  reaches it by two-bone IK (`Skeleton.SolveLimb`), and the foot then
  takes the held turn.
- **Limits.** A held foot turns at most `Pivot` (60°) from the motion's
  and sits at most `Slide` (0.35 m) from it. Past that it slides, and it
  also slides to wherever the leg can reach.
- **In the air**, a foot comes back to the motion's with time constant
  `SwingTime` (80 ms), so it lands where the motion puts it.
- **Setting out** from a stand, the gait starts at the double support
  before the foot on the side she goes to lifts (`startPhase`). So a
  strafe left leads with the left foot, rather than holding the left
  foot planted while the body crosses over it.

**Stepping.** Standing, a held foot gets left behind as she turns on
the spot or settles from a stop. It tolerates a good deal of twist
through the foot and leg first. When it is `StepDist` (20 cm) or
`StepTurn` (45°) from where the idle puts it, it steps:

- **Where it lands.** It steps to where the idle will put it once the
  body has turned the rest of the way to the heading it wants, at most
  `StepLead` (75°) of the turn ahead. So each step goes well into the
  turn.
- **When it is fine.** A foot near either place, where the idle puts it
  now or where a step would put it, doesn't step. So a foot that has
  stepped ahead waits while the body turns over it.
- **The step** takes `StepTime` (0.35 s), lifts `StepHeight` (7 cm),
  and eases the foot's offset to its landing.
- **Order.** The farther foot steps first, and one foot at a time. After
  a step, the other foot follows if it is `StepAfter` (0.3) of that far
  off.

So a turn about on the spot takes three steps, left and right in turn.
Following a focus round her at 45°/s takes about eight steps a turn.
The feet end near where the idle has them, within a few centimeters
and degrees. That is under what would make them step, so they stay.

`Feet()` reports each foot: planted, stepping, and its offset and turn
from the motion's. In the testbed, F lets the feet slide, to compare.

### Breathing

She breathes faster and deeper the harder she has been working:

- **Activity** is how fast the motions turn her spine, upper legs, lower
  legs, upper arms and forearms: the mean of their turning speeds,
  smoothed over `ActivityTime` (0.5 s). It is measured on the motion
  pose, before the rig's own turns. So it counts any motion she plays,
  not only her speed. The idle turns them hardly at all, the walk at
  about 0.9 rad/s, and the run at about 1.8.
- **Effort** is activity over `Activity` (1.8 rad/s, about the run's),
  squared, at most 1. So a steady walk is about a quarter of a run's
  effort.
- **Exertion** rises towards effort with time constant `ExertRise`
  (6 s), and falls back with `ExertFall` (15 s). So she is still
  breathing hard a while after she stops. `SetExertion` sets it, as
  though she had been working that hard.
- **The breath.** She takes `BreathRest` (0.25) breaths a second at
  rest, up to `BreathHard` (0.75) spent. Breathing in takes `Inhale`
  (0.4) of a breath at rest, up to half when spent, both eased. A
  breath at rest is `BreathDepth` (0.3) as deep as one spent.
- **What a full breath does.** It arches the chest `BreathChest` (4°,
  across `spine02` and `spine01`, with the breasts riding out). It
  raises the shoulders `BreathShoulders` (3°, at the clavicles). Past
  `JawFrom` (0.4) of exertion, she opens her mouth up to `BreathJaw`
  (8°), wider as she breathes in.

The breath goes on after the feet are held and before attending, so
the head still finds the focus. `Breath()` reports her exertion,
activity, rate and how full her lungs are.

### Tests (`lib/humanrig`)

The tests use the base body and the stock bakes:

- With the target ahead and the focus ahead, behind, left or right,
  she walks, backs up facing the focus, or strafes (right or left)
  facing it. The eyes stay within 3° of the focus.
- She stops at the target and stands idle.
- Turned back mid-walk, her velocity changes no faster than `Accel`,
  and she arcs round rather than stopping dead.
- The eyes lead the head. The torso helps past the head's easy reach.
  A focus behind turns her to face it, standing where she is.
- The planted feet's balls barely slide. Walking, turning as she walks,
  strafing, setting out and stopping, and turning on the spot, they
  slide at most a few centimeters all told, against about a meter
  each with `LockFeet` off. The legs reach their held feet.
- Turning about on the spot, the feet take two to four steps, in turn
  and never both at once. They end planted near where the idle puts
  them, facing the focus.
- Following a focus round her, she takes four to ten steps a turn.
- At full pace she runs at the run's speed, the walk all run. She slows
  back through the walk to stop at the target, and her held feet slide
  about 6 cm over 12 m (2.4 m not held).
- A slow pace walks at it. Strafing and backing up at full pace go no
  faster than their gaits, and don't run.
- Standing she stays rested. After 20 s, walking has tired her to about
  a quarter, and running nearly all the way. She breathes faster for
  each. Stopped, she recovers more slowly than she tired.
- Each breath raises her shoulders, beyond the motions: about 2 mm at
  rest, 7 mm spent. Spent she opens her mouth; at rest she doesn't.
- Every stock gait sets out at its double support, leading with either
  foot.

## The testbed: `games/figures`

Each figure has a rig and two targets in its own colour:

- the move target, a ball on the floor with x and z handles;
- the focus, a smaller ball with x, y and z handles.

**Dragging.** With the left button, drag a ball to move it over the
floor (the focus at its height). Drag a handle to move the target along
its axis. Dragging anywhere else orbits the camera.

**Drawing.** The handles are drawn through everything, so they can
always be grabbed. The balls are part of the scene.

**Captures.** For headless captures:

- `-move` and `-focus` place the targets, as `x,z;…` and `x,y,z;…`,
  one entry per figure. An empty entry keeps the default.
- `-yaw`, `-pitch`, `-dist` and `-at` place the camera.
- `-run` has the figures run.
- `-exert` starts them exerted (0 to 1), breathing hard.

**Keys.** Space has the figures run at full pace, and walk again.
`-run` starts them running. F lets the feet slide, to compare.

**Knocking out.** K hands the figures to their powered ragdolls,
driven towards the rig's last pose. The rig waits meanwhile.

## State

- [x] Moving with momentum, choosing the gait by the focus, and
  blending the gaits by direction and speed.
- [x] Tiered attention: eyes, head, torso, body.
- [x] The testbed's targets and dragging.
- [x] Holding the planted feet, and stepping round on the spot.
- [x] Running: the walk blends into the run by pace.
- [x] Breathing that follows exertion.
- [ ] IK blended with the motions (a held item).
- [ ] Uneven ground: the held feet keep the motions' heights.
