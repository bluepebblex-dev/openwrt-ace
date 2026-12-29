#!/usr/bin/env python3
# 把 world-atlas countries-50m TopoJSON 转成前端用的「国家版图多边形表」JS 片段。
# 输出：tools/cc_shapes.js.txt（供 make_atlas_detail.py 注入 atlas_detail.htm）
# 数据源：https://cdn.jsdelivr.net/npm/world-atlas@2/countries-50m.json
#         https://raw.githubusercontent.com/lukes/ISO-3166-Countries-with-Regional-Codes/master/all/all.json
#
# 设计：只取外环（跳过内洞），每环按最小像素步长抽稀，坐标量化到 0.1 度，
# 再按国家码打包，最终 gzip 后约 100KB，真机加载无压力。
import json, math, os, sys

TOPO = os.environ.get("ATLAS_TOPO", "/tmp/countries-50m.json")
TOPO110 = os.environ.get("ATLAS_TOPO_110", "/tmp/countries-110m.json")
ISO = os.environ.get("ATLAS_ISO", "/tmp/iso-codes.json")
OUT = os.path.join(os.path.dirname(os.path.abspath(__file__)), "cc_shapes.js.txt")
OUT_NP = os.path.join(os.path.dirname(os.path.abspath(__file__)), "np_shapes.js.txt")

topo = json.load(open(TOPO, encoding="utf-8"))
iso = json.load(open(ISO, encoding="utf-8"))
num2a2 = {}
for r in iso:
    num2a2[int(r["country-code"])] = r["alpha-2"]
# TopoJSON 特例：科索沃 XK、北塞浦路斯等无 numeric id
EXTRA = {"Kosovo": "XK", "Somaliland": "SO", "N. Cyprus": "CY", "Indian Ocean Ter.": "IO"}
NAME2A2 = {r["name"]: r["alpha-2"] for r in iso}
NAME2A2.update({
    "United States of America": "US", "Dem. Rep. Congo": "CD", "Congo": "CG",
    "Czechia": "CZ", "Eswatini": "SZ", "Timor-Leste": "TL", "Türkiye": "TR",
    "Turkey": "TR", "Côte d'Ivoire": "CI", "Cape Verde": "CV",
    "Central African Rep.": "CF", "Dominican Rep.": "DO", "Bosnia and Herz.": "BA",
    "S. Sudan": "SS", "Eq. Guinea": "GQ", "Solomon Is.": "SB",
    "Falkland Is.": "FK", "Fr. S. Antarctic Lands": "TF",
    "W. Sahara": "EH", "eSwatini": "SZ", "Myanmar": "MM",
    "Burma": "MM", "Vietnam": "VN", "Laos": "LA", "Syria": "SY",
    "Iran": "IR", "Russia": "RU", "South Korea": "KR", "North Korea": "KP",
    "Tanzania": "TZ", "Venezuela": "VE", "Bolivia": "BO", "Tunisia": "TN",
    "Moldova": "MD", "Micronesia": "FM", "Palestine": "PS",
    "Kyrgyzstan": "KG", "Tajikistan": "TJ", "Uzbekistan": "UZ",
    "Azerbaijan": "AZ", "Armenia": "AM", "Georgia": "GE", "Kazakhstan": "KZ",
    "Mongolia": "MN", "Nepal": "NP", "Bangladesh": "BD", "Sri Lanka": "LK",
    "Afghanistan": "AF", "Pakistan": "PK", "India": "IN", "China": "CN",
    "Japan": "JP", "Philippines": "PH", "Indonesia": "ID", "Malaysia": "MY",
    "Singapore": "SG", "Thailand": "TH", "Cambodia": "KH", "Brunei": "BN",
    "Australia": "AU", "New Zealand": "NZ", "Papua New Guinea": "PG",
    "Fiji": "FJ", "Samoa": "WS", "Tonga": "TO", "Vanuatu": "VU",
    "Canada": "CA", "Mexico": "MX", "Brazil": "BR", "Argentina": "AR",
    "Chile": "CL", "Colombia": "CO", "Peru": "PE", "Ecuador": "EC",
    "United Kingdom": "GB", "France": "FR", "Germany": "DE", "Italy": "IT",
    "Spain": "ES", "Portugal": "PT", "Netherlands": "NL", "Belgium": "BE",
    "Switzerland": "CH", "Austria": "AT", "Poland": "PL", "Sweden": "SE",
    "Norway": "NO", "Finland": "FI", "Denmark": "DK", "Iceland": "IS",
    "Ireland": "IE", "Greece": "GR", "Ukraine": "UA", "Romania": "RO",
    "Hungary": "HU", "Bulgaria": "BG", "Serbia": "RS", "Croatia": "HR",
    "Slovakia": "SK", "Slovenia": "SI", "Lithuania": "LT", "Latvia": "LV",
    "Estonia": "EE", "Belarus": "BY", "Albania": "AL", "Macedonia": "MK",
    "Montenegro": "ME", "Luxembourg": "LU", "Malta": "MT", "Cyprus": "CY",
    "South Africa": "ZA", "Egypt": "EG", "Nigeria": "NG", "Kenya": "KE",
    "Ethiopia": "ET", "Morocco": "MA", "Algeria": "DZ", "Libya": "LY",
    "Sudan": "SD", "Angola": "AO", "Ghana": "GH", "Mozambique": "MZ",
    "Madagascar": "MG", "Cameroon": "CM", "Zimbabwe": "ZW", "Zambia": "ZM",
    "Saudi Arabia": "SA", "Iraq": "IQ", "United Arab Emirates": "AE",
    "Israel": "IL", "Jordan": "JO", "Lebanon": "LB", "Oman": "OM",
    "Yemen": "YE", "Qatar": "QA", "Kuwait": "KW", "Bahrain": "BH",
})

# TopoJSON 解码
tr = topo["transform"]
sx, sy = tr["scale"]
tx, ty = tr["translate"]

def decode_arc(arc):
    x = y = 0
    out = []
    for dx, dy in arc:
        x += dx; y += dy
        out.append((x * sx + tx, y * sy + ty))
    return out

ARCS = [decode_arc(a) for a in topo["arcs"]]

def ring_from_indices(idxs):
    out = []
    for k in idxs:
        a = ARCS[~k] if k < 0 else ARCS[k]
        pts = list(reversed(a)) if k < 0 else a
        if out and out[-1] == pts[0]:
            out.extend(pts[1:])
        else:
            out.extend(pts)
    return out

def simplify(ring, tol=0.45, cap=260):
    # 按距离抽稀，保首尾闭合；0.45° ≈ 50km，在 880px 球上约 1px，肉眼无损
    if len(ring) < 4:
        return ring
    out = [ring[0]]
    for p in ring[1:-1]:
        q = out[-1]
        if (p[0] - q[0]) ** 2 + (p[1] - q[1]) ** 2 >= tol * tol:
            out.append(p)
    out.append(ring[-1])
    # 单个大陆环最多 cap 点，防止长海岸线拖慢 canvas
    if len(out) > cap:
        step = (len(out) - 1) / (cap - 1.0)
        out = [out[min(len(out) - 1, round(i * step))] for i in range(cap)]
        out[-1] = out[0]
    if len(out) < 4:
        return ring[:3] + [ring[0]]
    return out

def quant(ring):
    # 0.1 度量化，返回扁平 [lon,lat,lon,lat,...]，闭合
    res = []
    for lon, lat in ring:
        res.append(round(lon, 1)); res.append(round(lat, 1))
    if res[:2] != res[-2:]:
        res.extend(res[:2])
    return res

def cc_of(g):
    gid = g.get("id")
    if gid is not None:
        return num2a2.get(int(gid))
    nm = g.get("properties", {}).get("name", "")
    return EXTRA.get(nm) or NAME2A2.get(nm)

# ---- 极地轮廓（110m 数据）----
# 50m 的南极洲被切成 108 个碎块（没有完整大陆海岸线），110m 反而保留完整海岸线，
# 所以 AQ 单独取 110m 的真实南极洲；北极没有陆地，用「北极圈内（lat>=66.5）的陆地
# 轮廓」代表北极区（格陵兰、加拿大北极群岛、斯瓦尔巴、俄罗斯北岸、北欧北部）。
def load_topo(path):
    t = json.load(open(path, encoding="utf-8"))
    tr = t["transform"]; sx, sy = tr["scale"]; tx, ty = tr["translate"]
    def dec(a):
        x = y = 0; out = []
        for dx, dy in a:
            x += dx; y += dy
            out.append((x * sx + tx, y * sy + ty))
        return out
    return t, [dec(a) for a in t["arcs"]]

def unwrap(ring):
    # 跨日期变更线（±180）的环会连出横跨全图的长边，改成连续经度（超出 ±180 无所谓，投影是周期的）
    out = [ring[0]]
    for lon, lat in ring[1:]:
        prev = out[-1][0]
        while lon - prev > 180: lon -= 360
        while lon - prev < -180: lon += 360
        out.append((lon, lat))
    return out

def build_polar():
    t110, arcs110 = load_topo(TOPO110)
    def ring_idx(idxs):
        out = []
        for k in idxs:
            a = arcs110[~k] if k < 0 else arcs110[k]
            pts = list(reversed(a)) if k < 0 else a
            if out and out[-1] == pts[0]: out.extend(pts[1:])
            else: out.extend(pts)
        return out
    aq, np_ = [], []
    for g in t110["objects"]["countries"]["geometries"]:
        nm = (g.get("properties") or {}).get("name", "")
        polys = [g["arcs"]] if g["type"] == "Polygon" else g["arcs"]
        for poly in polys:
            if not poly: continue
            r = unwrap(ring_idx(poly[0]))
            if nm == "Antarctica" or g.get("id") == "010":
                q = quant(simplify(r, 0.6, 300))
                if len(q) >= 10: aq.append(q)
                continue
            lats = [p[1] for p in r]
            # 北极区 = 北极圈内的完整岛屿（格陵兰、加拿大北极群岛、斯瓦尔巴、俄罗斯北极岛）。
            # 按环质心纬度筛，保留完整轮廓——不做纬度裁剪，避免出现 lat=66.5 的平直切边。
            if sum(lats) / len(lats) < 66.5 or max(lats) < 68: continue
            q = quant(simplify(r, 0.7, 180))
            if len(q) >= 10: np_.append(q)
    return aq, np_

shapes = {}
unmapped = []
for g in topo["objects"]["countries"]["geometries"]:
    cc = cc_of(g)
    if not cc:
        unmapped.append(g.get("properties", {}).get("name"))
        continue
    typ = g["type"]
    polys = [g["arcs"]] if typ == "Polygon" else g["arcs"] if typ == "MultiPolygon" else []
    rings = []
    for poly in polys:
        if not poly:
            continue
        r = ring_from_indices(poly[0])  # 只取外环，跳过内洞（湖泊）
        r = simplify(r)
        r = quant(r)
        if len(r) >= 8:
            rings.append(r)
    if rings:
        shapes.setdefault(cc, []).extend(rings)

print("mapped cc:", len(shapes), "unmapped:", unmapped)

# 极地轮廓：覆盖 AQ（110m 真实南极洲）+ 输出北极圈陆地 NP
aq110, np110 = build_polar()
shapes["AQ"] = aq110
print("AQ(110m):", len(aq110), "rings", sum(len(r) // 2 for r in aq110), "pts")
print("NP(>=66.5):", len(np110), "rings", sum(len(r) // 2 for r in np110), "pts")
open(OUT_NP, "w", encoding="utf-8").write(
    "[" + ",".join("[" + ",".join(str(v) for v in r) + "]" for r in np110) + "]")

# 只保留 CC 表里有的码（由 make_atlas_detail.py 二次过滤更安全）
lines = []
for cc in sorted(shapes):
    rs = shapes[cc]
    lines.append('"%s":[%s]' % (cc, ",".join("[" + ",".join(str(v) for v in r) + "]" for r in rs)))
js = "{" + ",".join(lines) + "}"
open(OUT, "w", encoding="utf-8").write(js)
print("written:", OUT, len(js), "bytes")
