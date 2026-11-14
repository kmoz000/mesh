import bpy, bmesh, math, os
from mathutils import Vector

# T2 Relay, modelled from the product photos (docs/img/t2-front.png). Units: radome radius = 1.
# Front of the unit is -Y, up is +Z.

OUT = os.environ.get("GLB_OUT", "/tmp/t2-relay.glb")

# ---- clean scene ----
bpy.ops.wm.read_factory_settings(use_empty=True)

def lathe(name, profile, segments=96):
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

m_radome  = mat("Radome",  (0.93, 0.93, 0.92), 0.0,  0.28, 0.30)
m_base    = mat("Base",    (0.20, 0.205, 0.21), 0.55, 0.48)   # die-cast grey base
m_pole    = mat("Pole",    (0.13, 0.135, 0.14), 0.70, 0.45)
m_plastic = mat("Plastic", (0.015, 0.016, 0.018), 0.0, 0.50)  # black sealing caps / glands
m_ink     = mat("Ink",     (0.035, 0.04, 0.045), 0.0, 0.60)   # printed wordmark
m_teal    = mat("Teal",    (0.02, 0.50, 0.40), 0.0, 0.55)     # the antenna "Y"

parts = []

def add(ob, m):
    ob.data.materials.append(m); parts.append(ob); return ob

def along(ob, pos, d):
    """Point the object's local +Z along direction d and move it to pos."""
    ob.rotation_euler = Vector(d).to_track_quat('Z', 'Y').to_euler()
    ob.location = pos

def cyl(r, depth, pos, d, m, verts=40):
    bpy.ops.mesh.primitive_cylinder_add(radius=r, depth=depth, vertices=verts)
    ob = bpy.context.active_object
    along(ob, pos, d)
    return add(ob, m)

def tip(r, pos, d, m, flat=0.45):
    bpy.ops.mesh.primitive_uv_sphere_add(radius=r, segments=32, ring_count=16)
    ob = bpy.context.active_object
    ob.scale = (1, 1, flat)
    along(ob, pos, d)
    return add(ob, m)

# ---- radome: straight wall, broad rounded shoulders, nearly flat crown ----
WALL_H, CAP_H, N = 1.12, 0.85, 2.5            # superellipse cap -> the squared-off capsule
prof = [(1.0, 0.0), (1.0, WALL_H)]
for k in range(1, 41):
    t = k/40
    prof.append(((1 - t**N)**(1/N) if t < 1 else 0.0, WALL_H + CAP_H*t))
add(lathe("Radome", prof, 128), m_radome)

# ---- base: grey band under the dome that rounds into a shallow bowl ----
BOWL_Z, BOWL_R = -0.27, 0.45                   # where the band ends / flat bottom radius
bowl = [(BOWL_R, BOWL_Z - 0.35)]
for k in range(1, 17):
    t = (math.pi/2)*(1 - k/16)
    bowl.append((BOWL_R + 0.55*math.cos(t), BOWL_Z - 0.35*math.sin(t)))
bowl += [(1.03, -0.24), (1.03, -0.03), (1.015, 0.0), (0.98, 0.0)]
add(lathe("Base", bowl, 128), m_base)

# small screws around the top of the band
for i in range(12):
    a = 2*math.pi*(i + 0.5)/12
    d = (math.cos(a), math.sin(a), 0)
    cyl(0.016, 0.02, (1.03*d[0], 1.03*d[1], -0.06), d, m_pole, 12)

# ---- ports. Front panel: the two Ethernet cable glands (eth0 = default source, eth5).
#      Left boss: USB-C console under a screw cap. Right boss: breather vent. ----
PANEL_A  = math.radians(22)                    # panel leans down like the photo
pd = Vector((0, -math.cos(PANEL_A), -math.sin(PANEL_A)))
pc = Vector((0, -0.86, -0.30))
bpy.ops.mesh.primitive_cube_add(size=1)
panel = bpy.context.active_object
panel.scale = (0.78, 0.42, 0.26)
along(panel, pc, pd)
bev = panel.modifiers.new("b", 'BEVEL'); bev.width = 0.05; bev.segments = 4
bpy.ops.object.modifier_apply(modifier="b")
add(panel, m_base)

def gland(x, name):
    p = pc + pd*0.13 + Vector((x, 0, 0))
    cyl(0.108, 0.06, p + pd*0.03, pd, m_plastic, 6).name = name + "_nut"     # hex lock nut
    cyl(0.080, 0.10, p + pd*0.10, pd, m_plastic).name = name + "_body"
    cyl(0.090, 0.05, p + pd*0.17, pd, m_plastic, 6).name = name + "_seal"    # hex sealing nut
    tip(0.066, p + pd*0.195, pd, m_plastic).name = name + "_plug"

gland(-0.185, "eth0")
gland( 0.185, "eth5")

SIDE_A = math.radians(54)                      # side bosses sit 54 deg either side of front
def side_boss(sign, name, cap_r, cap_len):
    a = sign*SIDE_A
    d = Vector((math.sin(a), -math.cos(a), -0.28)).normalized()
    p = Vector((1.0*math.sin(a), -1.0*math.cos(a), -0.25))
    cyl(0.135, 0.14, p, d, m_base).name = name + "_boss"
    cyl(cap_r, cap_len, p + d*(0.07 + cap_len/2), d, m_plastic).name = name + "_cap"
    tip(cap_r, p + d*(0.07 + cap_len), d, m_plastic, 0.3).name = name + "_tip"

side_boss(-1, "usbc_console", 0.095, 0.07)
side_boss(+1, "vent",         0.080, 0.03)

# ---- curved ribs wrapping the bowl (skipped where the panel and bosses sit) ----
def rib(a, th=0.02):
    me = bpy.data.meshes.new("Rib"); ob = bpy.data.objects.new("Rib", me)
    bpy.context.collection.objects.link(ob)
    outer, inner = [], []
    for k in range(13):
        t = (math.pi/2)*k/12
        outer.append((BOWL_R + 0.60*math.cos(t), BOWL_Z - 0.40*math.sin(t)))
        inner.append((BOWL_R + 0.48*math.cos(t),  BOWL_Z - 0.28*math.sin(t)))
    loop = outer + inner[::-1]
    ca, sa = math.cos(a), math.sin(a)
    bm = bmesh.new()
    L = [bm.verts.new((r*ca + th*sa, r*sa - th*ca, z)) for r, z in loop]
    R = [bm.verts.new((r*ca - th*sa, r*sa + th*ca, z)) for r, z in loop]
    bm.faces.new(L); bm.faces.new(R[::-1])
    n = len(loop)
    for i in range(n):
        j = (i+1) % n
        bm.faces.new((L[j], L[i], R[i], R[j]))
    bmesh.ops.recalc_face_normals(bm, faces=bm.faces)
    bm.to_mesh(me); bm.free()
    return add(ob, m_base)

def from_front(a):                             # unsigned angle between heading a and -Y
    return abs((a + math.pi/2 + math.pi) % (2*math.pi) - math.pi)

NRIB = 30
for i in range(NRIB):
    a = 2*math.pi*i/NRIB
    f = from_front(a)
    if f < math.radians(27) or abs(f - SIDE_A) < math.radians(9):
        continue
    rib(a)

# ---- pole mount: bolted plate, gussets, pole with a through-hole ----
PLATE_Z = BOWL_Z - 0.35 - 0.02
cyl(0.46, 0.04, (0, 0, PLATE_Z), (0, 0, 1), m_base, 64)
for i in range(4):
    a = math.pi/4 + i*math.pi/2
    cyl(0.03, 0.05, (0.37*math.cos(a), 0.37*math.sin(a), PLATE_Z - 0.035), (0, 0, 1), m_plastic, 6)
for i in range(4):                             # triangular gussets, plate -> pole
    a = i*math.pi/2
    me = bpy.data.meshes.new("Gusset"); g = bpy.data.objects.new("Gusset", me)
    bpy.context.collection.objects.link(g)
    tri = [(0.10, PLATE_Z - 0.02), (0.42, PLATE_Z - 0.02), (0.10, PLATE_Z - 0.30)]
    ca, sa, th = math.cos(a), math.sin(a), 0.014
    bm = bmesh.new()
    L = [bm.verts.new((r*ca + th*sa, r*sa - th*ca, z)) for r, z in tri]
    R = [bm.verts.new((r*ca - th*sa, r*sa + th*ca, z)) for r, z in tri]
    bm.faces.new(L); bm.faces.new(R[::-1])
    for i2 in range(3):
        j = (i2+1) % 3
        bm.faces.new((L[j], L[i2], R[i2], R[j]))
    bmesh.ops.recalc_face_normals(bm, faces=bm.faces)
    bm.to_mesh(me); bm.free()
    add(g, m_base)
POLE_R, POLE_LEN = 0.12, 1.15
cyl(POLE_R, POLE_LEN, (0, 0, PLATE_Z - POLE_LEN/2), (0, 0, 1), m_pole, 48)
cyl(0.034, POLE_R*2 + 0.006, (0, 0, PLATE_Z - 0.62), (0, 1, 0), m_plastic, 20)   # through-hole

# ---- CYBER ANTENNAS wordmark, printed flat on the lower front of the radome.
#      The real logo is a light, squared, widely tracked face, so the letters are drawn
#      here as uniform strokes (no font dependency); the Y is the teal antenna glyph. ----
CAP_H, GLYPH_W, PITCH, LINE, STROKE = 0.100, 0.070, 0.128, 0.209, 0.011
BRAND_Z, PROUD = 0.39, 0.004
# strokes per glyph on a unit box (x right, y up)
GLYPHS = {
    'C': [[(1, 1), (0, 1), (0, 0), (1, 0)]],
    'B': [[(0, 0), (0, 1), (1, 1), (1, 0), (0, 0)], [(0, .5), (1, .5)]],
    'E': [[(1, 1), (0, 1), (0, 0), (1, 0)], [(0, .5), (.85, .5)]],
    'R': [[(0, 0), (0, 1), (1, 1), (1, .5), (0, .5)], [(.45, .5), (1, 0)]],
    'A': [[(0, 0), (.5, 1), (1, 0)], [(.2, .36), (.8, .36)]],
    'N': [[(0, 0), (0, 1), (1, 0), (1, 1)]],
    'T': [[(0, 1), (1, 1)], [(.5, 1), (.5, 0)]],
    'S': [[(1, 1), (0, 1), (0, .5), (1, .5), (1, 0), (0, 0)]],
    'Y': [[(0, 1), (1, 1), (.5, .45), (0, 1)], [(.5, .45), (.5, 0)]],   # antenna
}
bme = bpy.data.meshes.new("Brand"); brand = bpy.data.objects.new("Brand", bme)
bpy.context.collection.objects.link(brand)
bme.materials.append(m_ink); bme.materials.append(m_teal)
bm = bmesh.new()
Rw = 1.0 + PROUD
def on_wall(x, y):
    return bm.verts.new((Rw*math.sin(x/Rw), -Rw*math.cos(x/Rw), BRAND_Z + y))
lines = ["CYBER", "ANTENNAS"]
x_left = -((len(lines[1]) - 1)*PITCH + GLYPH_W)/2          # left-aligned, block centred
for li, word in enumerate(lines):
    y_base = LINE/2 - CAP_H/2 - li*LINE
    for ci, ch in enumerate(word):
        for stroke in GLYPHS[ch]:
            pts = [Vector((x_left + ci*PITCH + px*GLYPH_W, y_base + py*CAP_H)) for px, py in stroke]
            for a, b in zip(pts, pts[1:]):
                u = (b - a).normalized(); n = Vector((-u.y, u.x))*(STROKE/2)
                a2, b2 = a - u*(STROKE/2), b + u*(STROKE/2)   # square caps close the corners
                f = bm.faces.new([on_wall(*(a2 - n)), on_wall(*(b2 - n)),
                                  on_wall(*(b2 + n)), on_wall(*(a2 + n))])
                f.material_index = 1 if ch == 'Y' else 0
bm.normal_update()
for f in bm.faces:                              # print faces outward
    c = f.calc_center_median()
    if f.normal.dot(Vector((c.x, c.y, 0))) < 0:
        f.normal_flip()
bm.to_mesh(bme); bm.free()
parts.append(brand)

# ---- join, smooth curved surfaces while keeping hard edges crisp ----
bpy.ops.object.select_all(action='DESELECT')
for o in parts: o.select_set(True)
bpy.context.view_layer.objects.active = parts[0]
bpy.ops.object.join()
unit = bpy.context.active_object
unit.name = "T2_Relay"
try:
    bpy.ops.object.shade_auto_smooth(angle=math.radians(35))
except Exception as e:
    print("AUTO SMOOTH SKIPPED:", e)

# center on origin
bpy.ops.object.origin_set(type='ORIGIN_GEOMETRY', center='BOUNDS')
unit.location = (0, 0, 0)

# ---- export GLB ----
bpy.ops.object.select_all(action='DESELECT')
unit.select_set(True)
bpy.ops.export_scene.gltf(filepath=OUT, export_format='GLB',
    use_selection=True, export_apply=True, export_yup=True)
print("WROTE", OUT, "size", os.path.getsize(OUT))
