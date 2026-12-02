"""Render the CEO's six states into the picture sheets the board shows him from.

Run with Blender 5.2 LTS:
    blender -b goblin.blend -P render_states.py -- <out-dir>

It writes goblin-ceo-states-96.webp and goblin-ceo-states-192.webp: the same
sheet with 96 px pictures and with 192 px ones for sharp screens. Each sheet is
three pictures across and two down, in the order of STATES, which is the order
frontend/src/ceo-state.css places them in. Each picture is the home view of
render_stills.py with that state's face from goblin.blend and a small turn of
the head.
"""

import math
import os
import sys
import tempfile
from typing import NamedTuple

import bpy
import numpy

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from render_stills import VIEWS, place_camera, set_up_render, show_persona  # noqa: E402

ACROSS, DOWN = 3, 2
SIZES = (96, 192)
WEBP_QUALITY = 90


class Pose(NamedTuple):
    """How the head turns for a state: tipped to one side, and nodded down (or up when negative)."""

    tip_degrees: float
    nod_degrees: float


STATES = {
    "idle": Pose(0, 0),
    "thinking": Pose(4, -2),
    "working": Pose(0, 3),
    "waiting": Pose(0, 0),
    "done": Pose(0, -4),
    "failed": Pose(-3, 5),
}


def show_state(state: str) -> None:
    for layer in bpy.context.view_layer.layer_collection.children:
        if layer.name.startswith("face_"):
            layer.exclude = layer.name != "face_" + state
    pose = STATES[state]
    bpy.data.objects["head_pivot"].rotation_euler = (math.radians(pose.nod_degrees), math.radians(pose.tip_degrees), 0)


def save_sheet(pictures: list[str], size: int, path: str) -> None:
    """Lay the pictures out three across and two down and save them as one WebP."""
    sheet = numpy.zeros((DOWN * size, ACROSS * size, 4), dtype=numpy.float32)
    for index, picture in enumerate(pictures):
        image = bpy.data.images.load(picture)
        pixels = numpy.empty(size * size * 4, dtype=numpy.float32)
        image.pixels.foreach_get(pixels)
        bpy.data.images.remove(image)
        row, column = divmod(index, ACROSS)
        # Blender keeps an image's rows bottom first.
        bottom = (DOWN - 1 - row) * size
        sheet[bottom:bottom + size, column * size:(column + 1) * size] = pixels.reshape(size, size, 4)
    out = bpy.data.images.new(os.path.basename(path), ACROSS * size, DOWN * size, alpha=True)
    out.pixels.foreach_set(sheet.ravel())
    out.filepath_raw = path
    out.file_format = "WEBP"
    out.save(quality=WEBP_QUALITY)


def main() -> None:
    out_dir = sys.argv[sys.argv.index("--") + 1]
    show_persona("ceo")
    place_camera(VIEWS["home"])
    with tempfile.TemporaryDirectory() as work:
        for size in SIZES:
            set_up_render(size)
            pictures = []
            for state in STATES:
                show_state(state)
                picture = os.path.join(work, "%s-%d.png" % (state, size))
                bpy.context.scene.render.filepath = picture
                bpy.ops.render.render(write_still=True)
                pictures.append(picture)
            save_sheet(pictures, size, os.path.join(out_dir, "goblin-ceo-states-%d.webp" % size))


if __name__ == "__main__":
    main()
