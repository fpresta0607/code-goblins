"""Render the goblins' short frame loops into picture sheets the board cycles with CSS.

Run with Blender 5.2 LTS:
    blender -b goblin.blend -P render_loops.py -- <out-dir> <goblin> ...

The goblins are builder, reviewer and tester. For each one it writes two
loops, each one sheet of eight pictures in a row at the goblin's size
and at twice it for sharp screens:

- goblin-<goblin>-working-<size>.webp: the goblin at work, reading across its
  screen with a blink, the >_ cursor blinking.
- goblin-<goblin>-demon-<size>.webp: the same work in demon time, red light on
  its edges, a red glow off them onto the transparent background, and embers
  rising round it.

Each also gets goblin-<goblin>-still-<size>.webp, the one picture it shows
while it waits, is paused or sits idle. Every picture is the home view of
render_stills.py, rendered at twice its size and halved, so both sizes match.
"""

import math
import os
import sys
import tempfile
from typing import NamedTuple

import bmesh
import bpy
import numpy
from mathutils import Matrix

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from render_stills import VIEWS, place_camera, set_up_render, show_persona  # noqa: E402

SIZES = {"builder": 40, "reviewer": 40, "tester": 40}
WEBP_QUALITY = 85

# Each face's small nod of the head, in degrees, down (or up when negative).
NODS = {"idle": 0.0, "working": 3.0}


class Frame(NamedTuple):
    """One picture of a loop: where the eyes look, how open they are, the cursor, and the head's small turn toward the eyes."""

    look_across: float
    look_up: float
    openness: float
    is_cursor_on: bool
    turn_degrees: float
    flame: float


# Eight pictures at five a second: the eyes read across a line, blink at its
# end, drop to the next line and go back, while the cursor blinks. flame is
# how strongly demon time's glow burns in each picture.
FRAMES = (
    Frame(-0.08, 0.0, 1.0, True, -2.0, 1.0),
    Frame(-0.04, 0.0, 1.0, True, -1.0, 0.86),
    Frame(0.0, 0.0, 1.0, False, 0.0, 1.06),
    Frame(0.04, 0.0, 1.0, False, 1.0, 0.92),
    Frame(0.08, 0.0, 1.0, True, 2.0, 1.0),
    Frame(0.08, 0.0, 0.12, True, 2.0, 0.84),
    Frame(0.0, -0.035, 1.0, False, 0.0, 1.04),
    Frame(-0.08, -0.015, 1.0, False, -2.0, 0.9),
)

DEMON_RIM = "ff2a1a"
DEMON_EYE = "ff6a3d"
DEMON_GLOW = (1.0, 0.24, 0.14)
# The glow's reach as a share of the picture's width, and its strength.
DEMON_GLOW_REACH = 0.035
DEMON_GLOW_STRENGTH = 1.5


class Ember(NamedTuple):
    """An ember's place across the picture and in depth, where it starts in its rise, and its size."""

    across: float
    depth: float
    start: float
    radius: float


# Each ember rises the whole height once in the eight pictures, so the loop
# joins with no jump. Those in front keep to the sides, clear of the face,
# and those behind peek out past the goblin's edges.
EMBERS = (
    Ember(-1.7, -1.6, 0.0, 0.09),
    Ember(-1.3, 1.0, 0.5, 0.075),
    Ember(-0.8, 1.0, 0.25, 0.065),
    Ember(0.8, 1.0, 0.75, 0.08),
    Ember(1.35, -1.8, 0.375, 0.075),
    Ember(1.7, -1.4, 0.875, 0.09),
)
EMBER_BOTTOM = -2.3
EMBER_TOP = 1.3


def linear(hex_colour: str) -> tuple[float, float, float]:
    channels = []
    for start in (0, 2, 4):
        value = int(hex_colour[start:start + 2], 16) / 255
        channels.append(value / 12.92 if value <= 0.04045 else ((value + 0.055) / 1.055) ** 2.4)
    return channels[0], channels[1], channels[2]


def glowing(name: str, hex_colour: str, strength: float) -> bpy.types.Material:
    material = bpy.data.materials.new(name)
    shader = material.node_tree.nodes["Principled BSDF"]
    shader.inputs["Base Color"].default_value = (0, 0, 0, 1)
    shader.inputs["Emission Color"].default_value = (*linear(hex_colour), 1)
    shader.inputs["Emission Strength"].default_value = strength
    return material


def light_for_demon_time() -> None:
    """Turn the rim lights red and stronger, so the goblin's edges burn, and its eyes and >_ prompt ember red."""
    for name in ("rim_left", "rim_right"):
        light = bpy.data.lights[name]
        light.color = linear(DEMON_RIM)
        light.energy *= 2.5
    bpy.data.materials["eye"].node_tree.nodes["Principled BSDF"].inputs["Emission Color"].default_value = (*linear(DEMON_EYE), 1)
    glow = next(node for node in bpy.data.materials["eye_glow"].node_tree.nodes if node.type == "EMISSION")
    glow.inputs["Color"].default_value = (*linear(DEMON_EYE), 1)


def make_embers() -> list[bpy.types.Object]:
    material = glowing("ember", "ff8a3a", 5.0)
    embers = []
    for index in range(len(EMBERS)):
        mesh = bpy.data.meshes.new("ember_%d" % index)
        ember = bpy.data.objects.new("ember_%d" % index, mesh)
        bpy.context.scene.collection.objects.link(ember)
        shape = bmesh.new()
        bmesh.ops.create_icosphere(shape, subdivisions=2, radius=1)
        shape.to_mesh(mesh)
        shape.free()
        mesh.materials.append(material)
        ember.visible_shadow = False
        embers.append(ember)
    return embers


def place_embers(embers: list[bpy.types.Object], index: int) -> None:
    for ember, placing in zip(embers, EMBERS):
        rise = (placing.start + index / len(FRAMES)) % 1
        ember.location = (placing.across + 0.12 * math.sin(2 * math.pi * rise + placing.start * 6), placing.depth, EMBER_BOTTOM + rise * (EMBER_TOP - EMBER_BOTTOM))
        # An ember starts as a spark and shrinks to nothing as it reaches the
        # top, so it never pops in or out of sight as the loop joins.
        size = placing.radius * min(1.0, (1 - rise) * 2.5, 0.25 + rise * 3)
        ember.scale = (size, size, size)


def show_state(state: str) -> None:
    """Show the face collection of goblin.blend for this state, and nod the head for it."""
    for layer in bpy.context.view_layer.layer_collection.children:
        if layer.name.startswith("face_"):
            layer.exclude = layer.name != "face_" + state
    bpy.data.objects["head_pivot"].rotation_euler = (math.radians(NODS[state]), 0, 0)


def pose(frame: Frame, eye_rests: dict[str, Matrix]) -> None:
    """Move the working eyes and their light for one picture, blink them, and turn the head a little after them."""
    for name, rest in eye_rests.items():
        openness = frame.openness if name.startswith("eye_working") else 1 - (1 - frame.openness) * 0.6
        bpy.data.objects[name].matrix_basis = rest @ Matrix.Translation((frame.look_across, frame.look_up, 0)) @ Matrix.Diagonal((1, openness, 1, 1))
    bpy.data.objects["prompt_cursor"].hide_render = not frame.is_cursor_on
    head = bpy.data.objects["head_pivot"]
    head.rotation_euler.z = math.radians(frame.turn_degrees)


def read_picture(path: str) -> numpy.ndarray:
    image = bpy.data.images.load(path)
    width, height = image.size
    pixels = numpy.empty(width * height * 4, dtype=numpy.float32)
    image.pixels.foreach_get(pixels)
    bpy.data.images.remove(image)
    return pixels.reshape(height, width, 4)


def box_blur(values: numpy.ndarray, radius: int, axis: int) -> numpy.ndarray:
    padded = numpy.pad(values, [(radius + 1, radius) if dimension == axis else (0, 0) for dimension in range(values.ndim)])
    total = numpy.cumsum(padded, axis=axis)
    upper = numpy.take(total, range(2 * radius + 1, total.shape[axis]), axis=axis)
    lower = numpy.take(total, range(0, total.shape[axis] - 2 * radius - 1), axis=axis)
    return (upper - lower) / (2 * radius + 1)


def glow_off_edges(picture: numpy.ndarray, flame: float) -> numpy.ndarray:
    """Lay a red glow, spread from the goblin's own outline, behind it, so it shines off its edges onto a transparent background."""
    radius = max(1, round(picture.shape[1] * DEMON_GLOW_REACH / 2))
    spread = picture[:, :, 3]
    # Three box blurs in each direction come close to a soft round blur.
    for _ in range(3):
        spread = box_blur(box_blur(spread, radius, 0), radius, 1)
    glow_alpha = numpy.clip(spread * DEMON_GLOW_STRENGTH * flame, 0, 1)
    alpha = picture[:, :, 3]
    out_alpha = alpha + glow_alpha * (1 - alpha)
    out = numpy.zeros_like(picture)
    covered = out_alpha > 0
    for channel in range(3):
        mixed = picture[:, :, channel] * alpha + DEMON_GLOW[channel] * glow_alpha * (1 - alpha)
        out[:, :, channel][covered] = mixed[covered] / out_alpha[covered]
    out[:, :, 3] = out_alpha
    return out


def halve(picture: numpy.ndarray) -> numpy.ndarray:
    """Average each two by two block, weighting colour by coverage so edges keep their colour."""
    height, width = picture.shape[0] // 2, picture.shape[1] // 2
    alpha = picture[:, :, 3:4]
    premultiplied = numpy.concatenate((picture[:, :, :3] * alpha, alpha), axis=2)
    pooled = premultiplied.reshape(height, 2, width, 2, 4).mean(axis=(1, 3))
    out = pooled.copy()
    covered = pooled[:, :, 3] > 0
    out[:, :, :3][covered] = pooled[:, :, :3][covered] / pooled[:, :, 3:4][covered]
    return out


def save_row(pictures: list[numpy.ndarray], path: str) -> None:
    """Lay the pictures out in one row and save them as one WebP."""
    # Blender keeps an image's rows bottom first, as it reads them.
    sheet = numpy.concatenate(pictures, axis=1)
    height, width = sheet.shape[0], sheet.shape[1]
    out = bpy.data.images.new(os.path.basename(path), width, height, alpha=True)
    out.pixels.foreach_set(sheet.ravel())
    out.filepath_raw = path
    out.file_format = "WEBP"
    out.save(quality=WEBP_QUALITY)
    bpy.data.images.remove(out)


def render(path: str) -> numpy.ndarray:
    bpy.context.scene.render.filepath = path
    bpy.ops.render.render(write_still=True)
    return read_picture(path)


def save_both_sizes(pictures: list[numpy.ndarray], out_dir: str, name: str, size: int) -> None:
    save_row(pictures, os.path.join(out_dir, "%s-%d.webp" % (name, size * 2)))
    save_row([halve(picture) for picture in pictures], os.path.join(out_dir, "%s-%d.webp" % (name, size)))


def render_goblin(goblin: str, out_dir: str, work: str) -> None:
    size = SIZES[goblin]
    show_persona(goblin)
    show_state("working")
    place_camera(VIEWS["home"])
    set_up_render(size * 2)
    eye_rests = {part.name: part.matrix_basis.copy() for part in bpy.data.objects if part.name.startswith(("eye_working_", "eye_glow_working_"))}

    show_state("idle")
    still = render(os.path.join(work, "%s-still.png" % goblin))
    save_both_sizes([still], out_dir, "goblin-%s-still" % goblin, size)
    show_state("working")

    working = []
    for index, frame in enumerate(FRAMES):
        pose(frame, eye_rests)
        working.append(render(os.path.join(work, "%s-working-%d.png" % (goblin, index))))
    save_both_sizes(working, out_dir, "goblin-%s-working" % goblin, size)

    embers = make_embers()
    light_for_demon_time()
    demon = []
    for index, frame in enumerate(FRAMES):
        pose(frame, eye_rests)
        place_embers(embers, index)
        demon.append(glow_off_edges(render(os.path.join(work, "%s-demon-%d.png" % (goblin, index))), frame.flame))
    save_both_sizes(demon, out_dir, "goblin-%s-demon" % goblin, size)


def main() -> None:
    arguments = sys.argv[sys.argv.index("--") + 1:]
    out_dir, goblins = arguments[0], arguments[1:]
    blend = bpy.data.filepath
    with tempfile.TemporaryDirectory() as work:
        for goblin in goblins:
            # Each goblin starts from the saved model, so demon time's lights and embers never reach the next one.
            bpy.ops.wm.open_mainfile(filepath=blend)
            render_goblin(goblin, out_dir, work)


if __name__ == "__main__":
    main()
