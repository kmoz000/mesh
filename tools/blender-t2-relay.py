import bpy, bmesh, math, os
from mathutils import Vector

OUT = os.environ.get("GLB_OUT", "/tmp/t2-relay.glb")

# ---- clean scene ----
bpy.ops.wm.read_factory_settings(use_empty=True)

def lathe(name, profile, segments=96, smooth=True):
    """Solid of revolution around Z from a list of (radius, z) points (bottom->top)."""
    me = bpy.data.meshes.new(name)
    ob = bpy.data.objects.new(name, me)
    bpy.context.collection.objects.link(ob)
    bm = bmesh.new()
    rings = []
    for (r, z) in profile:
        ring = []
        for i in range(segments):
            a = 2*math.pi*i/segments
            ring.append(bm.verts.new((r*math.cos(a), r*math.sin(a), z)))
        rings.append(ring)
    bm.verts.ensure_lookup_table()
    for k in range(len(rings)-1):
        a, b = rings[k], rings[k+1]
        for i in range(segments):
            j = (i+1) % segments
            bm.faces.new((a[i], a[j], b[j], b[i]))
    # cap bottom and top if radius there > 0
    if profile[0][0] > 1e-4:
        bm.faces.new(list(reversed(rings[0])))
    if profile[-1][0] > 1e-4:
        bm.faces.new(rings[-1])
    bm.normal_update()
    bm.to_mesh(me); bm.free()
    if smooth:
        for p in me.polygons: p.use_smooth = True
    return ob

def mat(name, color, metallic=0.0, rough=0.4, coat=0.0):
    m = bpy.data.materials.new(name); m.use_nodes = True
    b = m.node_tree.nodes.get("Principled BSDF")
    def s(k, v):
        if k in b.inputs: b.inputs[k].default_value = v
    s("Base Color", (*color, 1))
    s("Metallic", metallic); s("Roughness", rough)
    s("Coat Weight", coat); s("Coat Roughness", 0.15)
    return m

m_radome = mat("Radome", (0.90, 0.90, 0.88), 0.0, 0.30, 0.25)
m_metal  = mat("Metal",  (0.30, 0.31, 0.33), 0.85, 0.42)
m_dark   = mat("Dark",   (0.18, 0.19, 0.21), 0.80, 0.50)

# ---- radome (white bullet cap): cylinder body curving to a domed top ----
prof = [
    (1.00, 0.00), (1.005, 0.55), (1.00, 1.05), (0.985, 1.30),
    (0.95, 1.52), (0.88, 1.72), (0.76, 1.90), (0.60, 2.04),
    (0.42, 2.15), (0.24, 2.22), (0.0, 2.26),
]
radome = lathe("Radome", prof, 128)
radome.data.materials.append(m_radome)

# ---- dark collar ring just under the dome ----
collar = lathe("Collar", [(1.02,-0.02),(1.06,-0.02),(1.07,0.06),(1.02,0.08)], 128)
collar.data.materials.append(m_metal)

# ---- mushroom-gill underside: inverted cone from collar down to the stem ----
gills = lathe("Gills", [
    (1.06,-0.02),(1.00,-0.14),(0.86,-0.26),(0.66,-0.38),(0.44,-0.48),(0.26,-0.55),(0.18,-0.60)
], 128)
gills.data.materials.append(m_dark)

# ---- radial fins on the gill underside (the vented skirt look) ----
fin_objs = []
NFIN = 28
for i in range(NFIN):
    a = 2*math.pi*i/NFIN
    bpy.ops.mesh.primitive_cube_add(size=1)
    f = bpy.context.active_object
    f.scale = (0.5, 0.018, 0.17)          # thin radial blade
    f.location = (0.62*math.cos(a), 0.62*math.sin(a), -0.30)
    f.rotation_euler = (0, 0.5, a)         # tilt down along the cone
    f.data.materials.append(m_dark)
    fin_objs.append(f)

# ---- ports: short connectors poking down from the underside ----
port_objs = []
for i in range(5):
    a = 2*math.pi*i/5 + 0.3
    bpy.ops.mesh.primitive_cylinder_add(radius=0.07, depth=0.16, vertices=24,
        location=(0.5*math.cos(a), 0.5*math.sin(a), -0.5))
    p = bpy.context.active_object
    p.rotation_euler = (math.radians(20)*math.cos(a+math.pi), math.radians(20)*math.sin(a+math.pi), 0)
    for pl in p.data.polygons: pl.use_smooth = True
    p.data.materials.append(m_metal); port_objs.append(p)

# ---- pole mount (stem) ----
bpy.ops.mesh.primitive_cylinder_add(radius=0.11, depth=0.95, vertices=40, location=(0,0,-1.05))
pole = bpy.context.active_object
for pl in pole.data.polygons: pl.use_smooth = True
pole.data.materials.append(m_metal)

# ---- join everything, add a bevel + subdivision for smoothness ----
objs = [radome, collar, gills] + fin_objs + port_objs + [pole]
bpy.ops.object.select_all(action='DESELECT')
for o in objs: o.select_set(True)
bpy.context.view_layer.objects.active = radome
bpy.ops.object.join()
unit = bpy.context.active_object
unit.name = "T2_Relay"

bev = unit.modifiers.new("Bevel", 'BEVEL'); bev.width = 0.01; bev.segments = 2
# Keep the lathe's native Z-up (dome tip at +Z); export_yup converts to glTF Y-up correctly.

# center on origin
bpy.ops.object.origin_set(type='ORIGIN_GEOMETRY', center='BOUNDS')
unit.location = (0,0,0)

# ---- export GLB ----
bpy.ops.object.select_all(action='DESELECT')
unit.select_set(True)
bpy.ops.export_scene.gltf(filepath=OUT, export_format='GLB',
    use_selection=True, export_apply=True, export_yup=True)
print("WROTE", OUT, "size", os.path.getsize(OUT))
