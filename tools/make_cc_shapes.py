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
ISO = os.environ.get("ATLAS_ISO", "/tmp/iso-codes.json")
OUT = os.path.join(os.path.dirname(os.path.abspath(__file__)), "cc_shapes.js.txt")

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

def simplify(ring, tol=0.45):
    # 按距离抽稀，保首尾闭合；0.45° ≈ 50km，在 880px 球上约 1px，肉眼无损
    if len(ring) < 4:
        return ring
    out = [ring[0]]
    for p in ring[1:-1]:
        q = out[-1]
        if (p[0] - q[0]) ** 2 + (p[1] - q[1]) ** 2 >= tol * tol:
            out.append(p)
    out.append(ring[-1])
    # 单个大陆环最多 260 点，防止 CN/US/AU 长海岸线拖慢 canvas
    if len(out) > 260:
        step = (len(out) - 1) / 259.0
        out = [out[min(len(out) - 1, round(i * step))] for i in range(260)]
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
# 只保留 CC 表里有的码（由 make_atlas_detail.py 二次过滤更安全）
lines = []
for cc in sorted(shapes):
    rs = shapes[cc]
    lines.append('"%s":[%s]' % (cc, ",".join("[" + ",".join(str(v) for v in r) + "]" for r in rs)))
js = "{" + ",".join(lines) + "}"
open(OUT, "w", encoding="utf-8").write(js)
print("written:", OUT, len(js), "bytes")
