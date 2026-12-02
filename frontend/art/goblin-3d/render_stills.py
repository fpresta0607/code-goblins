"""Render still pictures of one persona of the 3D Code Goblin.

Run with Blender 5.2 LTS, one view after another in one process:
    blender -b <goblin.blend> -P render_stills.py -- <persona> <out-dir> <view>=<pixels> ...

The views are front, three-quarter and home (the CEO at the size Home shows him).
"""

import math
import os
import sys
from typing import NamedTuple

import bpy
from mathutils import Vector

PERSONAS = ("ceo", "builder", "reviewer", "tester")

CAMERA_DISTANCE = 12.5


class View(NamedTuple):
    """Where the camera stands: turned round the goblin, raised, aimed at a height, and its lens."""

    turn_degrees: float
    height: float
    aim_z: float
    lens: float


VIEWS = {
    "front": View(turn_degrees=0.0, height=1.2, aim_z=-0.55, lens=88),
    "three-quarter": View(turn_degrees=35.0, height=1.4, aim_z=-0.55, lens=88),
    "home": View(turn_degrees=0.0, height=1.2, aim_z=-0.42, lens=104),
}


def show_persona(persona: str) -> None:
    for layer in bpy.context.view_layer.layer_collection.children:
        if layer.name in PERSONAS:
            layer.exclude = layer.name != persona


def place_camera(view: View) -> None:
    camera = bpy.context.scene.camera
    turn = math.radians(view.turn_degrees)
    aim = Vector((0, 0, view.aim_z))
    camera.location = aim + Vector((math.sin(turn) * CAMERA_DISTANCE, -math.cos(turn) * CAMERA_DISTANCE, view.height))
    camera.rotation_euler = (aim - camera.location).to_track_quat("-Z", "Y").to_euler()
    camera.data.lens = view.lens


def set_up_render(pixels: int) -> None:
    scene = bpy.context.scene
    scene.render.engine = "BLENDER_EEVEE"
    scene.render.resolution_x = pixels
    scene.render.resolution_y = pixels
    scene.render.resolution_percentage = 100
    scene.render.film_transparent = True
    scene.render.image_settings.file_format = "PNG"
    scene.render.image_settings.color_mode = "RGBA"
    scene.eevee.taa_render_samples = 128
    scene.eevee.use_raytracing = True
    scene.view_settings.view_transform = "AgX"
    scene.view_settings.look = "AgX - Punchy"


def main() -> None:
    arguments = sys.argv[sys.argv.index("--") + 1:]
    persona, out_dir = arguments[0], arguments[1]
    show_persona(persona)
    for request in arguments[2:]:
        view_name, pixels = request.split("=")
        set_up_render(int(pixels))
        place_camera(VIEWS[view_name])
        bpy.context.scene.render.filepath = os.path.join(out_dir, "%s-%s-%s.png" % (persona, view_name, pixels))
        bpy.ops.render.render(write_still=True)


if __name__ == "__main__":
    main()
