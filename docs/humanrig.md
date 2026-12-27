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
- The `Motions` are the stock idle and the four gaits, `walk`,
  `strafe-left`, `walk-back` and `strafe-right` (`MotionNames`). They
  are bound to the body: the figure's bakes, or their solves.
  `SetMotion` swaps one in later, when its solve finishes.

The AI calls these:

- `MoveTo(p)` and `Stop()` set and drop the move target.
- `Focus(p)` and `Unfocus()` set and drop the focus.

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
(5°).

**Blending the motions.** The motions are mixed from her velocity in
her own frame:

- **The gaits.** The two gaits either side of the way she goes are
  blended by angle (smoothstepped), so a diagonal is half a walk and
  half a strafe. Every gait is 32 frames with the left foot striking at
  0, so they share one phase.
- **In place.** Each gait plays in place: its offset minus its travel
  so far. The rig moves the body itself.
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

**Knocking out.** K hands the figures to their powered ragdolls,
driven towards the rig's last pose. The rig waits meanwhile.

## State

- [x] Moving with momentum, choosing the gait by the focus, and
  blending the gaits by direction and speed.
- [x] Tiered attention: eyes, head, torso, body.
- [x] The testbed's targets and dragging.
- [ ] Turning on the spot steps: the feet slide for now.
- [ ] Running: the run cycle is in the library, but not yet a gait the
  rig uses.
- [ ] Breathing that follows exertion.
- [ ] IK blended with the motions (a held item).
- [ ] Foot locking: the blends slip a little, between gaits and at low
  speed.
