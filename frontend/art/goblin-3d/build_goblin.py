"""Build the 3D Code Goblin in Blender from simple shapes and save it as a .blend.

The model follows the board's painted goblin art in frontend/public/assets:
a green head with a black visor in a thick green frame, round glowing eyes and
the >_ prompt, big ears with a lighter inner ear, a tuft on top, a dark hoodie
with its hood and drawstrings, and arms crossed with green hands. The CEO wears
the crown. The builder, reviewer and tester carry their props: goggles and a
laptop, a book, headphones and a laptop.

Each persona is a collection. "goblin" is shared by all of them. Each of the
CEO's six states (idle, thinking, working, waiting, done and failed) is a face
collection of its own, and only the idle face shows unless a render picks
another (render_loops.py shows the working one).

Run with Blender 5.2 LTS:
    blender -b --factory-startup -P build_goblin.py -- <out.blend>
"""

import math
import sys
from collections.abc import Callable, Sequence
from typing import NamedTuple

import bmesh
import bpy
from mathutils import Matrix, Vector

Colour = tuple[float, float, float, float]
Point = tuple[float, float, float] | Vector
Builder = Callable[[bmesh.types.BMesh], None]
Materials = dict[str, bpy.types.Material]
Outline = list[tuple[float, float]]

# The head is a superellipsoid: rounder than a box, flatter in front than a ball.
HEAD_HALF_WIDTH = 1.25
HEAD_HALF_DEPTH = 1.0
HEAD_HALF_HEIGHT = 0.94
HEAD_ROUNDNESS = 2.2

# The visor is a rounded rectangle on the face, a little below the middle.
VISOR_CENTRE_Z = -0.06
VISOR_HALF_WIDTH = 0.94
VISOR_HALF_HEIGHT = 0.55
VISOR_ROUNDNESS = 3.0

EYE_RADIUS = 0.155
EYE_SPACING = 0.36

# The head hangs from a pivot at the top of the neck and sits a little lower
# than it was built, so it rests on the hood as in the art.
NECK_Z = -0.85
HEAD_DROP = -0.1

COLOURS = {
    "skin": "5fcf5a",
    "inner_ear": "86d867",
    "visor": "07090b",
    "eye": "7af5d2",
    "eye_waiting": "f3c578",
    "eye_failed": "ef8e83",
    "hoodie": "131517",
    "drawstring": "5c4b40",
    "gold": "f2b632",
    "laptop": "8a9096",
    "leaf": "5fcf5a",
    "book_cover": "5a3a24",
    "pages": "efe4cc",
    "headphones": "2b3238",
    "headphone_ring": "5ee0f0",
    "brass": "c9973a",
    "leather": "6b4428",
    "lens": "9fc7d6",
}


def linear(hex_colour: str) -> Colour:
    channels = []
    for start in (0, 2, 4):
        value = int(hex_colour[start:start + 2], 16) / 255
        channels.append(value / 12.92 if value <= 0.04045 else ((value + 0.055) / 1.055) ** 2.4)
    return (*channels, 1.0)


def principled(
    name: str, colour: str, roughness: float = 0.5, metallic: float = 0.0, coat: float = 0.0, subsurface: float = 0.0, sheen: float = 0.0,
) -> bpy.types.Material:
    material = bpy.data.materials.new(name)
    shader = material.node_tree.nodes["Principled BSDF"]
    shader.inputs["Base Color"].default_value = linear(colour)
    shader.inputs["Roughness"].default_value = roughness
    shader.inputs["Metallic"].default_value = metallic
    shader.inputs["Coat Weight"].default_value = coat
    shader.inputs["Coat Roughness"].default_value = 0.25
    shader.inputs["Subsurface Weight"].default_value = subsurface
    shader.inputs["Subsurface Radius"].default_value = (0.4, 1.0, 0.35)
    shader.inputs["Subsurface Scale"].default_value = 0.08
    shader.inputs["Sheen Weight"].default_value = sheen
    material.diffuse_color = linear(colour)
    return material


def glowing(name: str, colour: str, strength: float) -> bpy.types.Material:
    material = bpy.data.materials.new(name)
    shader = material.node_tree.nodes["Principled BSDF"]
    shader.inputs["Base Color"].default_value = (0, 0, 0, 1)
    shader.inputs["Roughness"].default_value = 0.6
    shader.inputs["Emission Color"].default_value = linear(colour)
    shader.inputs["Emission Strength"].default_value = strength
    material.diffuse_color = linear(colour)
    return material


def halo(name: str, colour: str, strength: float) -> bpy.types.Material:
    """A soft round light that fades to nothing at its edge, added over what is behind it."""
    material = bpy.data.materials.new(name)
    material.surface_render_method = "BLENDED"
    nodes = material.node_tree.nodes
    links = material.node_tree.links
    nodes.clear()
    coordinates = nodes.new("ShaderNodeTexCoord")
    gradient = nodes.new("ShaderNodeTexGradient")
    gradient.gradient_type = "SPHERICAL"
    mapping = nodes.new("ShaderNodeMapping")
    mapping.inputs["Location"].default_value = (-1, -1, 0)
    mapping.inputs["Scale"].default_value = (2, 2, 1)
    falloff = nodes.new("ShaderNodeMath")
    falloff.operation = "POWER"
    falloff.inputs[1].default_value = 2.2
    emission = nodes.new("ShaderNodeEmission")
    emission.inputs["Color"].default_value = linear(colour)
    brightness = nodes.new("ShaderNodeMath")
    brightness.operation = "MULTIPLY"
    brightness.inputs[1].default_value = strength
    transparent = nodes.new("ShaderNodeBsdfTransparent")
    add = nodes.new("ShaderNodeAddShader")
    output = nodes.new("ShaderNodeOutputMaterial")
    links.new(coordinates.outputs["UV"], mapping.inputs["Vector"])
    links.new(mapping.outputs["Vector"], gradient.inputs["Vector"])
    links.new(gradient.outputs["Fac"], falloff.inputs[0])
    links.new(falloff.outputs["Value"], brightness.inputs[0])
    links.new(brightness.outputs["Value"], emission.inputs["Strength"])
    links.new(transparent.outputs["BSDF"], add.inputs[0])
    links.new(emission.outputs["Emission"], add.inputs[1])
    links.new(add.outputs["Shader"], output.inputs["Surface"])
    material.diffuse_color = linear(colour)
    return material


def signed_power(value: float, exponent: float) -> float:
    return math.copysign(abs(value) ** exponent, value)


def head_surface(x: float, z: float) -> tuple[Vector, Vector]:
    """The point on the head's front at (x, z) and the way the surface faces there."""
    rest = 1 - abs(x / HEAD_HALF_WIDTH) ** HEAD_ROUNDNESS - abs(z / HEAD_HALF_HEIGHT) ** HEAD_ROUNDNESS
    y = -HEAD_HALF_DEPTH * max(rest, 0) ** (1 / HEAD_ROUNDNESS)
    power = HEAD_ROUNDNESS - 1
    normal = Vector((
        signed_power(x, power) / HEAD_HALF_WIDTH ** HEAD_ROUNDNESS,
        signed_power(y, power) / HEAD_HALF_DEPTH ** HEAD_ROUNDNESS,
        signed_power(z, power) / HEAD_HALF_HEIGHT ** HEAD_ROUNDNESS,
    )).normalized()
    return Vector((x, y, z)), normal


def on_face(x: float, z: float, lift: float) -> tuple[Vector, Vector]:
    point, normal = head_surface(x, z)
    return point + normal * lift, normal


def visor_outline(angle: float, scale: float = 1.0) -> tuple[float, float]:
    exponent = 2 / VISOR_ROUNDNESS
    return (
        scale * VISOR_HALF_WIDTH * signed_power(math.cos(angle), exponent),
        VISOR_CENTRE_Z + scale * VISOR_HALF_HEIGHT * signed_power(math.sin(angle), exponent),
    )


def new_object(
    name: str, mesh: bpy.types.Mesh, collection: bpy.types.Collection, material: bpy.types.Material | None = None, should_smooth: bool = True, subdivide: int = 0,
) -> bpy.types.Object:
    if material is not None:
        mesh.materials.append(material)
    if should_smooth:
        mesh.shade_smooth()
    obj = bpy.data.objects.new(name, mesh)
    collection.objects.link(obj)
    if subdivide:
        modifier = obj.modifiers.new("Smooth", "SUBSURF")
        modifier.levels = 0
        modifier.render_levels = subdivide
    return obj


def mesh_from(name: str, build: Builder) -> bpy.types.Mesh:
    shape = bmesh.new()
    build(shape)
    mesh = bpy.data.meshes.new(name)
    shape.to_mesh(mesh)
    shape.free()
    return mesh


def ellipsoid(
    name: str, collection: bpy.types.Collection, material: bpy.types.Material, centre: Point, scale: Point, rotation: Point = (0, 0, 0), segments: tuple[int, int] = (32, 20),
) -> bpy.types.Object:
    def build(shape: bmesh.types.BMesh) -> None:
        bmesh.ops.create_uvsphere(shape, u_segments=segments[0], v_segments=segments[1], radius=1)
    obj = new_object(name, mesh_from(name, build), collection, material)
    obj.location = centre
    obj.scale = scale
    obj.rotation_euler = rotation
    return obj


def slab(width: float, depth: float, height: float) -> Builder:
    def build(shape: bmesh.types.BMesh) -> None:
        bmesh.ops.create_cube(shape, size=1)
        bmesh.ops.scale(shape, vec=(width, depth, height), verts=shape.verts)
    return build


def tube(
    name: str, collection: bpy.types.Collection, material: bpy.types.Material, points: Sequence[Vector], radius: float, is_closed: bool = False,
) -> bpy.types.Object:
    """A round tube along a smooth path, turned into a mesh so new_object can shade it smooth."""
    curve = bpy.data.curves.new(name, "CURVE")
    curve.dimensions = "3D"
    curve.bevel_depth = radius
    curve.bevel_resolution = 4
    curve.resolution_u = max(2, 48 // len(points))
    curve.use_fill_caps = not is_closed
    spline = curve.splines.new("BEZIER")
    spline.bezier_points.add(len(points) - 1)
    for bezier, point in zip(spline.bezier_points, points):
        bezier.co = point
        bezier.handle_left_type = "AUTO"
        bezier.handle_right_type = "AUTO"
    spline.use_cyclic_u = is_closed
    holder = bpy.data.objects.new(name + "_path", curve)
    collection.objects.link(holder)
    evaluated = holder.evaluated_get(bpy.context.evaluated_depsgraph_get())
    mesh = bpy.data.meshes.new_from_object(evaluated)
    bpy.data.objects.remove(holder)
    bpy.data.curves.remove(curve)
    return new_object(name, mesh, collection, material)


def build_head(collection: bpy.types.Collection, materials: Materials) -> bpy.types.Object:
    def build(shape: bmesh.types.BMesh) -> None:
        bmesh.ops.create_uvsphere(shape, u_segments=56, v_segments=36, radius=1)
        exponent = 2 / HEAD_ROUNDNESS
        for vertex in shape.verts:
            x, y, z = vertex.co
            vertex.co = (
                HEAD_HALF_WIDTH * signed_power(x, exponent),
                HEAD_HALF_DEPTH * signed_power(y, exponent),
                HEAD_HALF_HEIGHT * signed_power(z, exponent),
            )
    return new_object("head", mesh_from("head", build), collection, materials["skin"], subdivide=2)


def build_visor(collection: bpy.types.Collection, materials: Materials) -> bpy.types.Object:
    rings, around = 12, 96

    def build(shape: bmesh.types.BMesh) -> None:
        centre_point, _ = on_face(0, VISOR_CENTRE_Z, 0.012)
        centre = shape.verts.new(centre_point)
        previous = None
        for ring in range(1, rings + 1):
            scale = ring / rings
            row = []
            for step in range(around):
                x, z = visor_outline(2 * math.pi * step / around, scale)
                point, _ = on_face(x, z, 0.012)
                row.append(shape.verts.new(point))
            for step in range(around):
                following = (step + 1) % around
                if previous is None:
                    shape.faces.new((centre, row[following], row[step]))
                else:
                    shape.faces.new((previous[step], previous[following], row[following], row[step]))
            previous = row
    return new_object("visor", mesh_from("visor", build), collection, materials["visor"])


def build_frame(collection: bpy.types.Collection, materials: Materials) -> bpy.types.Object:
    """The thick green frame round the visor, raised off the face."""
    points = []
    for step in range(64):
        x, z = visor_outline(2 * math.pi * step / 64, 1.035)
        point, _ = on_face(x, z, 0.005)
        points.append(point)
    return tube("visor_frame", collection, materials["skin"], points, 0.075, is_closed=True)


def place_on_face(obj: bpy.types.Object, x: float, z: float, lift: float) -> bpy.types.Object:
    point, normal = on_face(x, z, lift)
    obj.matrix_world = Matrix.Translation(point) @ normal.to_track_quat("Z", "Y").to_matrix().to_4x4()
    return obj


def round_eye(side: int) -> Outline:
    return [(EYE_RADIUS * math.cos(angle), EYE_RADIUS * math.sin(angle)) for angle in (2 * math.pi * step / 40 for step in range(40))]


def focused_eye(side: int) -> Outline:
    """A round eye a little narrowed, as when reading."""
    return [(x, y * 0.72) for x, y in round_eye(side)]


def smiling_eye(side: int) -> Outline:
    """An arch with round ends, the eye of a smile."""
    middle, half_thickness, drop = EYE_RADIUS * 0.95, EYE_RADIUS * 0.45, EYE_RADIUS * 0.45
    arc = [math.pi * step / 24 for step in range(25)]
    cap = [math.pi + math.pi * step / 12 for step in range(1, 12)]
    outline = [((middle + half_thickness) * math.cos(angle), (middle + half_thickness) * math.sin(angle) - drop) for angle in arc]
    outline += [(-middle + half_thickness * math.cos(angle), half_thickness * math.sin(angle) - drop) for angle in cap]
    outline += [((middle - half_thickness) * math.cos(angle), (middle - half_thickness) * math.sin(angle) - drop) for angle in reversed(arc)]
    outline += [(middle + half_thickness * math.cos(angle), half_thickness * math.sin(angle) - drop) for angle in cap]
    return outline


def tired_eye(side: int) -> Outline:
    """A round eye half closed under a lid that droops to the outside, sorry rather than cross."""
    def lid(x: float) -> float:
        return -side * 0.38 * x
    return [(x, min(y, lid(x))) for x, y in round_eye(side)]


class Face(NamedTuple):
    """How one state draws the eyes: their outline, their colour, how far they look from the middle and how far their light reaches.

    A shaped eye keeps its light close, so its shape still reads at 96 px.
    """

    outline: Callable[[int], Outline]
    colour: str
    look_across: float
    look_up: float
    glow_reach: float = 2.6


FACES = {
    "idle": Face(round_eye, "eye", 0.0, 0.0),
    "thinking": Face(round_eye, "eye", 0.06, 0.08),
    "working": Face(focused_eye, "eye", 0.02, -0.05),
    "waiting": Face(round_eye, "eye_waiting", 0.0, 0.0),
    "done": Face(smiling_eye, "eye", 0.0, 0.0, glow_reach=1.8),
    "failed": Face(tired_eye, "eye_failed", 0.0, -0.02, glow_reach=1.8),
}


def build_faces(materials: Materials) -> None:
    """Each state's pair of glowing eyes, each with its soft light, in a face collection of its own."""
    for state, face in FACES.items():
        collection = bpy.data.collections.new("face_" + state)
        bpy.context.scene.collection.children.link(collection)
        for side, name in ((-1, "left"), (1, "right")):
            x = side * EYE_SPACING + face.look_across
            z = VISOR_CENTRE_Z + 0.03 + face.look_up
            eye_name = "eye_%s_%s" % (state, name)

            def flat(shape: bmesh.types.BMesh) -> None:
                shape.faces.new([shape.verts.new((across, up, 0)) for across, up in face.outline(side)])
            eye = new_object(eye_name, mesh_from(eye_name, flat), collection, materials[face.colour], should_smooth=False)
            eye.visible_shadow = False
            place_on_face(eye, x, z, 0.022)

            reach = EYE_RADIUS * face.glow_reach

            def plane(shape: bmesh.types.BMesh) -> None:
                for corner in ((-1, -1), (1, -1), (1, 1), (-1, 1)):
                    shape.verts.new((corner[0] * reach, corner[1] * reach, 0))
                shape.faces.new(shape.verts)
            glow_name = "eye_glow_%s_%s" % (state, name)
            glow = new_object(glow_name, mesh_from(glow_name, plane), collection, materials[face.colour + "_glow"], should_smooth=False)
            glow.visible_shadow = False
            uv_layer = glow.data.uv_layers.new(name="UVMap")
            for loop in glow.data.loops:
                corner = glow.data.vertices[loop.vertex_index].co
                uv_layer.data[loop.index].uv = (corner.x / (2 * reach) + 0.5, corner.y / (2 * reach) + 0.5)
            place_on_face(glow, x, z, 0.017)
        bpy.context.view_layer.layer_collection.children[collection.name].exclude = state != "idle"


def build_prompt(collection: bpy.types.Collection, materials: Materials) -> None:
    """The >_ prompt at the visor's lower right, as the art has it."""
    def bar(shape: bmesh.types.BMesh) -> None:
        bmesh.ops.create_cube(shape, size=1)
    strokes = (
        ("prompt_upper", 0.62, -0.18, 0.11, -0.62),
        ("prompt_lower", 0.62, -0.24, 0.11, 0.62),
        ("prompt_cursor", 0.75, -0.27, 0.105, 0.0),
    )
    for name, x, z, length, angle in strokes:
        obj = new_object(name, mesh_from(name, bar), collection, materials["eye"], should_smooth=False)
        obj.visible_shadow = False
        place_on_face(obj, x, z, 0.02)
        obj.matrix_world = obj.matrix_world @ Matrix.Rotation(angle, 4, "Z") @ Matrix.Diagonal((length, 0.028, 0.008, 1))


def bent_cone(
    name: str, collection: bpy.types.Collection, material: bpy.types.Material, radius: float, length: float, flatness: float, bend: float, fullness: float = 1.0,
) -> bpy.types.Object:
    """A cone along +Z from its base at the origin, flattened in Y and curled back in +Y.

    A fullness under 1 swells its sides into a leaf, as the ears in the art have.
    """
    rings, around = 14, 40

    def build(shape: bmesh.types.BMesh) -> None:
        base = shape.verts.new((0, 0, 0))
        tip = shape.verts.new((0, bend, length))
        previous = None
        for ring in range(rings):
            along = ring / rings
            width = radius * (1 - along) ** fullness
            row = []
            for step in range(around):
                angle = 2 * math.pi * step / around
                row.append(shape.verts.new((math.cos(angle) * width, math.sin(angle) * width * flatness + bend * along * along, along * length)))
            for step in range(around):
                following = (step + 1) % around
                if previous is None:
                    shape.faces.new((base, row[following], row[step]))
                else:
                    shape.faces.new((previous[step], previous[following], row[following], row[step]))
            previous = row
        for step in range(around):
            shape.faces.new((previous[step], previous[(step + 1) % around], tip))
    return new_object(name, mesh_from(name, build), collection, material, subdivide=2)


def aim(direction: Vector, facing: Vector) -> Matrix:
    """A rotation that turns +Z to direction and -Y as near to facing as it can."""
    forward = direction.normalized()
    back = -(facing - forward * facing.dot(forward)).normalized()
    side = back.cross(forward)
    return Matrix((side, back, forward)).transposed().to_4x4()


def build_ears(collection: bpy.types.Collection, materials: Materials) -> None:
    for side, name in ((-1, "left"), (1, "right")):
        direction = Vector((side, 0.12, 0.6))
        facing = Vector((side * 0.2, -1, 0.15))
        turn = aim(direction, facing)
        root = Vector((side * 0.9, 0.1, 0.12))
        outer = bent_cone("ear_" + name, collection, materials["skin"], 0.55, 1.38, 0.5, 0.1, fullness=0.62)
        outer.matrix_world = Matrix.Translation(root) @ turn
        inner = bent_cone("ear_inner_" + name, collection, materials["inner_ear"], 0.35, 0.98, 0.3, 0.07, fullness=0.62)
        inner.matrix_world = Matrix.Translation(root + turn.to_3x3() @ Vector((0, -0.17, 0.26))) @ turn


def build_tuft(collection: bpy.types.Collection, materials: Materials) -> bpy.types.Object:
    tuft = bent_cone("tuft", collection, materials["skin"], 0.3, 0.78, 0.55, 0.42)
    tuft.matrix_world = Matrix.Translation((0.02, 0.08, 0.8)) @ Matrix.Rotation(math.radians(-90), 4, "Z") @ Matrix.Rotation(math.radians(-14), 4, "X")
    return tuft


def build_body(collection: bpy.types.Collection, materials: Materials) -> None:
    neck = bpy.data.meshes.new("neck")
    shape = bmesh.new()
    bmesh.ops.create_cone(shape, cap_ends=False, segments=32, radius1=0.62, radius2=0.42, depth=0.7)
    shape.to_mesh(neck)
    shape.free()
    neck_object = new_object("neck", neck, collection, materials["skin"])
    neck_object.location = (0, 0.05, -1.2)

    ellipsoid("torso", collection, materials["hoodie"], (0, 0.25, -1.78), (1.18, 0.85, 0.8))

    def hood_shape(shape: bmesh.types.BMesh) -> None:
        # A soft roll of cloth round the neck: thin and low in front, where the
        # drawstrings hang, thick and high at the back, where the hood lies.
        around, across = 56, 14
        rows = []
        for step in range(around):
            angle = 2 * math.pi * step / around
            back = (1 + math.sin(angle)) / 2
            radius = 0.13 + 0.24 * back
            height = -0.3 + 0.58 * back * back
            centre = Vector((math.cos(angle) * (0.74 + 0.1 * back) * 1.12, math.sin(angle) * (0.68 + 0.12 * back), height))
            outward = Vector((math.cos(angle), math.sin(angle), 0))
            row = []
            for turn in range(across):
                tilt = 2 * math.pi * turn / across
                row.append(shape.verts.new(centre + outward * math.cos(tilt) * radius + Vector((0, 0, math.sin(tilt) * radius * 1.15))))
            rows.append(row)
        for step in range(around):
            row, following = rows[step], rows[(step + 1) % around]
            for turn in range(across):
                after = (turn + 1) % across
                shape.faces.new((row[turn], following[turn], following[after], row[after]))
    new_object("hood", mesh_from("hood", hood_shape), collection, materials["hoodie"], subdivide=1).location = (0, 0.12, -1.06)
    ellipsoid("hood_back", collection, materials["hoodie"], (0, 0.72, -0.72), (0.92, 0.42, 0.62), (math.radians(-18), 0, 0))

    for side, name in ((-1, "left"), (1, "right")):
        top = Vector((side * 0.19, -0.64, -1.34))
        points = [top, top + Vector((side * 0.02, -0.06, -0.2)), top + Vector((side * 0.04, -0.09, -0.4))]
        tube("drawstring_" + name, collection, materials["drawstring"], points, 0.026)
        tip = ellipsoid("drawstring_tip_" + name, collection, materials["drawstring"], points[-1] + Vector((0, -0.01, -0.06)), (0.04, 0.04, 0.08), segments=(12, 8))
        tip.rotation_euler = (math.radians(-12), 0, 0)


def build_arm(name: str, collection: bpy.types.Collection, materials: Materials, points: Sequence[Vector], radius: float) -> None:
    """A sleeve along points that ends in a rolled cuff with a green hand coming out of it.

    The hand starts inside the sleeve and passes through the cuff, whose hole
    is narrower than the wrist, so cloth meets skin with no gap from any side.
    """
    tube("sleeve_" + name, collection, materials["hoodie"], points, radius)
    wrist = points[-1]
    reach = (points[-1] - points[-2]).normalized()
    turn = aim(reach, Vector((0, -1, 0)))
    across, up = turn.col[0].xyz, turn.col[1].xyz
    cuff_centre = wrist - reach * 0.03
    cuff = [cuff_centre + (across * math.cos(angle) + up * math.sin(angle)) * radius * 0.72 for angle in (2 * math.pi * step / 24 for step in range(24))]
    tube("cuff_" + name, collection, materials["hoodie"], cuff, radius * 0.34, is_closed=True)
    hand = ellipsoid("hand_" + name, collection, materials["skin"], (0, 0, 0), (1, 1, 1))
    hand.matrix_world = Matrix.Translation(wrist + reach * 0.15) @ turn @ Matrix.Diagonal((0.18, 0.15, 0.25, 1))


def build_crossed_arms(collection: bpy.types.Collection, materials: Materials) -> None:
    # The left forearm crosses on top and its hand rests by the right elbow.
    # The right forearm crosses below and its hand comes out under the left elbow.
    build_arm("left", collection, materials, [
        Vector((-0.9, -0.05, -1.5)), Vector((-0.95, -0.5, -1.95)), Vector((-0.25, -0.92, -1.9)), Vector((0.46, -0.9, -1.84)),
    ], 0.235)
    build_arm("right", collection, materials, [
        Vector((0.9, -0.05, -1.5)), Vector((0.94, -0.48, -2.1)), Vector((0.25, -0.84, -2.2)), Vector((-0.46, -0.86, -2.12)),
    ], 0.23)


def build_holding_arms(collection: bpy.types.Collection, materials: Materials) -> None:
    for side, name in ((-1, "left"), (1, "right")):
        build_arm("hold_" + name, collection, materials, [
            Vector((side * 1.2, 0.08, -1.5)), Vector((side * 1.08, -0.55, -2.05)), Vector((side * 0.58, -1.15, -1.95)),
        ], 0.28)


def build_crown(collection: bpy.types.Collection, materials: Materials) -> bpy.types.Object:
    """A gold band whose top edge rises into five rounded points, each with a ball."""
    points, around, rows = 5, 120, 4

    def band(shape: bmesh.types.BMesh) -> None:
        grid = []
        for step in range(around):
            angle = 2 * math.pi * step / around
            peak = abs(((angle * points / (2 * math.pi)) % 1) - 0.5) * 2
            top = 0.2 + 0.3 * (1 - peak) ** 1.4
            row = []
            for level in range(rows + 1):
                height = top * level / rows
                radius = 0.6 + 0.12 * height
                row.append(shape.verts.new((math.sin(angle) * radius, -math.cos(angle) * radius * 0.9, height)))
            grid.append(row)
        for step in range(around):
            row, following = grid[step], grid[(step + 1) % around]
            for level in range(rows):
                shape.faces.new((row[level], following[level], following[level + 1], row[level + 1]))
    crown = new_object("crown", mesh_from("crown", band), collection, materials["gold"])
    crown.modifiers.new("Thickness", "SOLIDIFY").thickness = 0.06
    crown.modifiers.new("Smooth", "SUBSURF").render_levels = 2
    for index in range(points):
        angle = 2 * math.pi * (index + 0.5) / points
        radius = 0.6 + 0.12 * 0.5
        ball = ellipsoid("crown_ball_%d" % index, collection, materials["gold"], (math.sin(angle) * radius, -math.cos(angle) * radius * 0.9, 0.53), (0.1, 0.1, 0.1), segments=(16, 10))
        ball.parent = crown
    crown.location = (0, 0.04, 0.84)
    crown.rotation_euler = (math.radians(-5), 0, 0)
    return crown


def build_laptop(collection: bpy.types.Collection, materials: Materials, name: str) -> bpy.types.Object:
    laptop = bpy.data.objects.new(name, None)
    collection.objects.link(laptop)

    base = new_object(name + "_base", mesh_from(name + "_base", slab(1.15, 0.78, 0.05)), collection, materials["laptop"], should_smooth=False)
    base.modifiers.new("Round", "BEVEL").width = 0.02
    base.parent = laptop
    # The lid stands at the far edge with its back to the camera, leaning
    # toward the goblin, who reads its screen.
    lid = new_object(name + "_lid", mesh_from(name + "_lid", slab(1.15, 0.04, 0.76)), collection, materials["laptop"], should_smooth=False)
    lid.modifiers.new("Round", "BEVEL").width = 0.02
    lid.parent = laptop
    lid.location = (0, -0.39 + 0.38 * math.sin(math.radians(15)), 0.38 * math.cos(math.radians(15)))
    lid.rotation_euler = (math.radians(-15), 0, 0)

    def leaf(shape: bmesh.types.BMesh) -> None:
        bmesh.ops.create_circle(shape, cap_ends=True, segments=32, radius=0.1)
        for vertex in shape.verts:
            vertex.co.x *= 0.6
    logo = new_object(name + "_leaf", mesh_from(name + "_leaf", leaf), collection, materials["leaf"], should_smooth=False)
    logo.parent = lid
    logo.location = (0, -0.025, 0.04)
    logo.rotation_euler = (math.radians(90), math.radians(35), 0)
    laptop.location = (0, -1.25, -1.95)
    return laptop


def build_book(collection: bpy.types.Collection, materials: Materials) -> bpy.types.Object:
    """An open book held up to the visor: the camera sees its covers and the edges of its pages."""
    book = bpy.data.objects.new("book", None)
    collection.objects.link(book)

    for side, name in ((-1, "left"), (1, "right")):
        opening = Matrix.Rotation(-side * math.radians(16), 4, "Y")
        cover = new_object("book_cover_" + name, mesh_from("book_cover_" + name, slab(0.52, 0.7, 0.035)), collection, materials["book_cover"], should_smooth=False)
        cover.modifiers.new("Round", "BEVEL").width = 0.012
        cover.parent = book
        cover.matrix_basis = opening @ Matrix.Translation((side * 0.26, 0, 0))
        pages = new_object("book_pages_" + name, mesh_from("book_pages_" + name, slab(0.48, 0.64, 0.07)), collection, materials["pages"], should_smooth=False)
        pages.parent = book
        pages.matrix_basis = opening @ Matrix.Translation((side * 0.25, 0, 0.05))
    book.location = (0.05, -1.32, -1.72)
    book.rotation_euler = (math.radians(-50), 0, 0)
    return book


def build_headphones(collection: bpy.types.Collection, materials: Materials) -> None:
    centre_z = -0.05
    band_points = [Vector((math.cos(math.pi * step / 12) * 1.3, 0.0, centre_z + math.sin(math.pi * step / 12) * 1.12)) for step in range(13)]
    tube("headphone_band", collection, materials["headphones"], band_points, 0.07)
    for side, name in ((-1, "left"), (1, "right")):
        def cup(shape: bmesh.types.BMesh) -> None:
            bmesh.ops.create_cone(shape, cap_ends=True, segments=48, radius1=0.32, radius2=0.32, depth=0.24)
        cup_object = new_object("headphone_cup_" + name, mesh_from("headphone_cup_" + name, cup), collection, materials["headphones"], subdivide=2)
        cup_object.location = (side * 1.24, -0.05, centre_z)
        cup_object.rotation_euler = (0, math.radians(90), 0)
        tube("headphone_ring_" + name, collection, materials["headphone_ring"], [
            Vector((side * 1.37, -0.05 + math.cos(angle) * 0.25, centre_z + math.sin(angle) * 0.25)) for angle in [2 * math.pi * step / 32 for step in range(32)]
        ], 0.03, is_closed=True)


def build_goggles(collection: bpy.types.Collection, materials: Materials) -> None:
    height = 0.62
    rest = 1 - (height / HEAD_HALF_HEIGHT) ** HEAD_ROUNDNESS
    reach = rest ** (1 / HEAD_ROUNDNESS)
    strap_points = []
    for step in range(48):
        angle = 2 * math.pi * step / 48
        x, y = math.cos(angle), math.sin(angle)
        scale = (abs(x) ** HEAD_ROUNDNESS + abs(y) ** HEAD_ROUNDNESS) ** (-1 / HEAD_ROUNDNESS)
        strap_points.append(Vector((x * scale * HEAD_HALF_WIDTH * reach * 1.02, y * scale * HEAD_HALF_DEPTH * reach * 1.02, height)))
    tube("goggle_strap", collection, materials["leather"], strap_points, 0.06, is_closed=True)
    for side, name in ((-1, "left"), (1, "right")):
        def rim(shape: bmesh.types.BMesh) -> None:
            bmesh.ops.create_cone(shape, cap_ends=False, segments=48, radius1=0.29, radius2=0.25, depth=0.18)
        rim_object = new_object("goggle_rim_" + name, mesh_from("goggle_rim_" + name, rim), collection, materials["brass"])
        rim_object.modifiers.new("Thickness", "SOLIDIFY").thickness = 0.05
        place_on_face(rim_object, side * 0.4, height, 0.08)

        def lens(shape: bmesh.types.BMesh) -> None:
            bmesh.ops.create_circle(shape, cap_ends=True, segments=48, radius=0.25)
        lens_object = new_object("goggle_lens_" + name, mesh_from("goggle_lens_" + name, lens), collection, materials["lens"])
        place_on_face(lens_object, side * 0.4, height, 0.15)


def hang_from_neck(collection: bpy.types.Collection, head_parts: Sequence[bpy.types.Object]) -> bpy.types.Object:
    """Hang every part of the head from one pivot at the neck, so the head can tilt and nod as one."""
    pivot = bpy.data.objects.new("head_pivot", None)
    collection.objects.link(pivot)
    pivot.location = (0, 0, NECK_Z)
    for part in head_parts:
        part.parent = pivot
        part.matrix_parent_inverse = Matrix.Translation((0, 0, -NECK_Z))
    pivot.location.z += HEAD_DROP
    return pivot


def build_stage() -> None:
    scene = bpy.context.scene
    camera_data = bpy.data.cameras.new("camera")
    camera_data.lens = 70
    camera = bpy.data.objects.new("camera", camera_data)
    scene.collection.objects.link(camera)
    scene.camera = camera
    camera.location = (0, -11.5, 0.6)
    camera.rotation_euler = (math.radians(89), 0, 0)

    lights = (
        ("key", (-4.0, -5.0, 4.5), 1600, 4.0, "ffffff"),
        ("fill", (4.5, -4.5, 0.0), 550, 6.0, "eafff6"),
        ("rim_left", (-3.5, 4.0, 2.5), 700, 3.0, "8ff5d6"),
        ("rim_right", (3.5, 4.0, 1.5), 500, 3.0, "ffffff"),
    )
    for name, location, power, size, colour in lights:
        light_data = bpy.data.lights.new(name, "AREA")
        light_data.energy = power
        light_data.size = size
        light_data.color = linear(colour)[:3]
        light = bpy.data.objects.new(name, light_data)
        scene.collection.objects.link(light)
        light.location = location
        light.rotation_euler = (Vector((0, 0, -0.6)) - Vector(location)).to_track_quat("-Z", "Y").to_euler()

    world = bpy.data.worlds.new("studio")
    world.color = (0.03, 0.04, 0.045)
    background = world.node_tree.nodes["Background"]
    background.inputs["Color"].default_value = (0.05, 0.06, 0.065, 1)
    background.inputs["Strength"].default_value = 1.4
    scene.world = world


def main() -> None:
    out_path = sys.argv[sys.argv.index("--") + 1]
    bpy.ops.wm.read_factory_settings(use_empty=True)

    materials = {
        "skin": principled("skin", COLOURS["skin"], roughness=0.42, coat=0.25, subsurface=0.05),
        "inner_ear": principled("inner_ear", COLOURS["inner_ear"], roughness=0.5, subsurface=0.05),
        "visor": principled("visor", COLOURS["visor"], roughness=0.12, coat=1.0),
        "eye": glowing("eye", COLOURS["eye"], 2.6),
        "eye_glow": halo("eye_glow", COLOURS["eye"], 1.4),
        "eye_waiting": glowing("eye_waiting", COLOURS["eye_waiting"], 2.6),
        "eye_waiting_glow": halo("eye_waiting_glow", COLOURS["eye_waiting"], 1.4),
        "eye_failed": glowing("eye_failed", COLOURS["eye_failed"], 2.6),
        "eye_failed_glow": halo("eye_failed_glow", COLOURS["eye_failed"], 1.4),
        "hoodie": principled("hoodie", COLOURS["hoodie"], roughness=0.85, sheen=0.3),
        "drawstring": principled("drawstring", COLOURS["drawstring"], roughness=0.8),
        "gold": principled("gold", COLOURS["gold"], roughness=0.28, metallic=1.0),
        "laptop": principled("laptop", COLOURS["laptop"], roughness=0.35, metallic=0.8),
        "leaf": glowing("leaf", COLOURS["leaf"], 1.5),
        "book_cover": principled("book_cover", COLOURS["book_cover"], roughness=0.7),
        "pages": principled("pages", COLOURS["pages"], roughness=0.9),
        "headphones": principled("headphones", COLOURS["headphones"], roughness=0.4, coat=0.5),
        "headphone_ring": glowing("headphone_ring", COLOURS["headphone_ring"], 3.0),
        "brass": principled("brass", COLOURS["brass"], roughness=0.3, metallic=1.0),
        "leather": principled("leather", COLOURS["leather"], roughness=0.75),
        "lens": principled("lens", COLOURS["lens"], roughness=0.05, coat=1.0),
    }

    collections = {}
    for name in ("goblin", "ceo", "builder", "reviewer", "tester"):
        collections[name] = bpy.data.collections.new(name)
        bpy.context.scene.collection.children.link(collections[name])

    goblin = collections["goblin"]
    build_head(goblin, materials)
    build_visor(goblin, materials)
    build_frame(goblin, materials)
    build_faces(materials)
    build_prompt(goblin, materials)
    build_ears(goblin, materials)
    tuft = bpy.data.collections.new("tuft")
    build_tuft(tuft, materials)
    build_crown(collections["ceo"], materials)
    build_goggles(collections["builder"], materials)
    build_headphones(collections["tester"], materials)
    hang_from_neck(goblin, [obj for obj in bpy.data.objects if obj.parent is None])

    build_body(goblin, materials)
    build_crossed_arms(collections["ceo"], materials)
    holding = bpy.data.collections.new("holding_arms")
    build_holding_arms(holding, materials)
    for name in ("builder", "reviewer", "tester"):
        collections[name].children.link(holding)
        collections[name].children.link(tuft)
    laptop = build_laptop(collections["builder"], materials, "laptop")
    for part in (laptop, *laptop.children_recursive):
        collections["tester"].objects.link(part)
    build_book(collections["reviewer"], materials)

    build_stage()
    bpy.context.preferences.filepaths.save_version = 0
    bpy.ops.wm.save_as_mainfile(filepath=out_path, compress=True)


main()
