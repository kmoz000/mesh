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
#      Light, widely tracked, left-aligned; the Y is the teal antenna glyph. ----
BRAND_W, BRAND_Z, PROUD = 0.97, 0.39, 0.004
try:
    cu = bpy.data.curves.new("BrandCurve", 'FONT')
    cu.body = "CYBER\nANTENNAS"
    cu.align_x = 'LEFT'; cu.align_y = 'TOP'
    cu.size = 1.0; cu.space_character = 1.5; cu.space_line = 1.08
    cu.offset = 0.010                         # nudge stroke weight to match the print
    for fp in ("/System/Library/Fonts/HelveticaNeue.ttc",
               "/System/Library/Fonts/Supplemental/Arial.ttf"):
        if os.path.exists(fp):
            try: cu.font = bpy.data.fonts.load(fp); break
            except Exception: pass
    brand = bpy.data.objects.new("Brand", cu)
    bpy.context.collection.objects.link(brand)
    bpy.ops.object.select_all(action='DESELECT')
    bpy.context.view_layer.objects.active = brand; brand.select_set(True)
    bpy.ops.object.convert(target='MESH')
    brand = bpy.context.active_object
    brand.data.materials.append(m_ink); brand.data.materials.append(m_teal)

    bm = bmesh.new(); bm.from_mesh(brand.data)
    # split into glyph islands
    seen, islands = set(), []
    for v in bm.verts:
        if v in seen: continue
        stack, isl = [v], []
        seen.add(v)
        while stack:
            u = stack.pop(); isl.append(u)
            for e in u.link_edges:
                w = e.other_vert(u)
                if w not in seen: seen.add(w); stack.append(w)
        islands.append(isl)
    ys = [v.co.y for v in bm.verts]; ymid = (min(ys) + max(ys))/2
    top = sorted([i for i in islands if sum(v.co.y for v in i)/len(i) > ymid],
                 key=lambda i: min(v.co.x for v in i))
    # swap the Y (2nd glyph, top line) for the antenna glyph: open triangle on a stem
    yv = top[1]
    x0, x1 = min(v.co.x for v in yv), max(v.co.x for v in yv)
    y0, y1 = min(v.co.y for v in yv), max(v.co.y for v in yv)
    bmesh.ops.delete(bm, geom=yv, context='VERTS')
    xc, s, ym = (x0 + x1)/2, 0.11, y0 + (y1 - y0)*0.45
    def quad(pts):
        f = bm.faces.new([bm.verts.new((x, y, 0)) for x, y in pts]); f.material_index = 1
    quad([(xc - s/2, y0), (xc + s/2, y0), (xc + s/2, ym), (xc - s/2, ym)])           # stem
    quad([(x0, y1), (x1, y1), (x1 - s*0.9, y1 - s), (x0 + s*0.9, y1 - s)])           # top bar
    quad([(x0, y1), (x0 + s*1.1, y1), (xc + s/2, ym), (xc - s/2, ym)])               # left arm
    quad([(x1 - s*1.1, y1), (x1, y1), (xc + s/2, ym), (xc - s/2, ym)])               # right arm
    # scale to the photo's width, centre the block, wrap it onto the cylinder wall
    xs = [v.co.x for v in bm.verts]; ys = [v.co.y for v in bm.verts]
    k = BRAND_W/(max(xs) - min(xs))
    cx, cy = (max(xs) + min(xs))/2, (max(ys) + min(ys))/2
    Rw = 1.0 + PROUD
    for v in bm.verts:
        x, y = (v.co.x - cx)*k, (v.co.y - cy)*k
        v.co = Vector((Rw*math.sin(x/Rw), -Rw*math.cos(x/Rw), BRAND_Z + y))
    bm.normal_update()
    for f in bm.faces:                          # print faces outward
        if f.normal.dot(Vector((f.calc_center_median().x, f.calc_center_median().y, 0))) < 0:
            f.normal_flip()
    bm.to_mesh(brand.data); bm.free()
    parts.append(brand)
except Exception as e:
    print("BRAND SKIPPED:", e)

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
