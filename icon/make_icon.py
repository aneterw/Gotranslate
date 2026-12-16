"""Render the GoTranslate globe/terminal icon to a 512x512 PNG and a multi-size ICO.

Draws the design directly with Pillow (no browser screenshot) so the art is
always centred and fills the canvas.
"""
import math
from PIL import Image, ImageDraw, ImageFont

OUT = r"L:\Projects\GoTranslate\icon\icon.png"
OUT_ICO = r"L:\Projects\GoTranslate\icon\icon.ico"

S = 512
SCALE = S / 256.0  # svg coords are 256x256 -> scale up to 512


def sc(v):
    return int(round(v * SCALE))


# --- colour palette (from the SVG) -------------------------------------------
BG_TOP = (13, 31, 20)
BG_BOT = (7, 20, 16)
DOT = (22, 56, 42)
GLOBE_C1 = (63, 174, 99)
GLOBE_MID = (47, 158, 84)
GLOBE_C2 = (31, 122, 62)
LATTICE = (191, 245, 207)
LAND = (216, 255, 223)
GLOW = (87, 227, 137)
PROMPT = (63, 174, 99)
ACCENT = GLOW


def rounded_rect_mask(size, radius):
    m = Image.new("L", size, 0)
    d = ImageDraw.Draw(m)
    d.rounded_rectangle([0, 0, size[0] - 1, size[1] - 1], radius=radius, fill=255)
    return m


def lerp(c1, c2, t):
    return tuple(int(a + (b - a) * t) for a, b in zip(c1, c2))


def main():
    img = Image.new("RGBA", (S, S), (0, 0, 0, 0))

    # rounded-rect clip so nothing spills outside the tile
    radius = sc(54)
    clip = rounded_rect_mask((S, S), radius)

    # --- background vertical gradient ---------------------------------------
    bg = Image.new("RGBA", (S, S))
    px = bg.load()
    for y in range(S):
        t = y / (S - 1)
        c = lerp(BG_TOP, BG_BOT, t)
        for x in range(S):
            px[x, y] = c + (255,)
    img.alpha_composite(bg)

    # subtle dot grid
    dot_layer = Image.new("RGBA", (S, S), (0, 0, 0, 0))
    dd = ImageDraw.Draw(dot_layer)
    step = sc(6)
    r_dot = sc(1)
    for gy in range(0, S + 1, step):
        for gx in range(0, S + 1, step):
            dd.ellipse([gx - r_dot, gy - r_dot, gx + r_dot, gy + r_dot], fill=DOT + (140,))
    img.alpha_composite(dot_layer)

    draw = ImageDraw.Draw(img)

    # --- globe ---------------------------------------------------------------
    cx, cy, r = sc(128), sc(128), sc(60)
    # radial-ish fill: build a radial gradient tile then mask to circle
    tile = Image.new("RGBA", (2 * r + 1, 2 * r + 1), (0, 0, 0, 0))
    tpx = tile.load()
    for ty in range(2 * r + 1):
        for tx in range(2 * r + 1):
            dx, dy = tx - r, ty - r
            dist = math.hypot(dx, dy)
            if dist <= r:
                t = dist / r
                if t < 0.55:
                    c = lerp(GLOBE_C1, GLOBE_MID, t / 0.55)
                else:
                    c = lerp(GLOBE_MID, GLOBE_C2, (t - 0.55) / 0.45)
                tpx[tx, ty] = c + (255,)
    mask = Image.new("L", tile.size, 0)
    ImageDraw.Draw(mask).ellipse([0, 0, 2 * r, 2 * r], fill=255)
    tile.putalpha(mask)
    img.alpha_composite(tile, (cx - r, cy - r))

    # lattice (meridians / parallels)
    d = ImageDraw.Draw(img)
    lw = max(1, sc(1.4))
    d.ellipse([cx - r, cy - r, cx + r, cy + r], outline=LATTICE + (217,), width=lw)
    d.ellipse([cx - sc(40), cy - r, cx + sc(40), cy + r], outline=LATTICE + (217,), width=lw)
    d.ellipse([cx - sc(20), cy - r, cx + sc(20), cy + r], outline=LATTICE + (217,), width=lw)
    d.line([cx - r, cy, cx + r, cy], fill=LATTICE + (217,), width=lw)
    d.line([cx - sc(56), cy - sc(30), cx + sc(56), cy - sc(30)], fill=LATTICE + (217,), width=lw)
    d.line([cx - sc(56), cy + sc(30), cx + sc(56), cy + sc(30)], fill=LATTICE + (217,), width=lw)

    # land dots
    land = [
        (106, 100, 4), (120, 94, 4), (134, 98, 4),
        (110, 114, 5), (126, 110, 4), (142, 114, 4),
        (100, 126, 4), (116, 124, 5), (132, 126, 4),
        (148, 122, 4), (112, 142, 4), (128, 140, 5),
        (144, 144, 4), (158, 130, 3), (158, 148, 3),
        (98, 142, 3),
    ]
    for lx, ly, lr in land:
        rr = sc(lr)
        d.ellipse([sc(lx) - rr, sc(ly) - rr, sc(lx) + rr, sc(ly) + rr], fill=LAND + (140,))

    # orbital ring (dashed ellipse, rotated -18deg)
    ring = Image.new("RGBA", (S, S), (0, 0, 0, 0))
    rd = ImageDraw.Draw(ring)
    rx, ry = sc(82), sc(28)
    for ang in range(0, 360, 4):
        a = math.radians(ang)
        px_ = rx * math.cos(a)
        py_ = ry * math.sin(a)
        # rotate -18deg around globe centre
        th = math.radians(-18)
        xr = px_ * math.cos(th) - py_ * math.sin(th)
        yr = px_ * math.sin(th) + py_ * math.cos(th)
        x = cx + xr
        y = cy + yr
        if (ang // 4) % 2 == 0:  # dash
            rd.ellipse([x - sc(0.8), y - sc(0.8), x + sc(0.8), y + sc(0.8)], fill=LATTICE + (204,))
    img.alpha_composite(ring)

    # --- text: terminal prompts + multilingual glyphs -----------------------
    try:
        monofont = ImageFont.truetype("Consolas.ttf", sc(22))
        unifont = ImageFont.truetype("msyh.ttc", sc(24))
        unifont_sm = ImageFont.truetype("msyh.ttc", sc(22))
    except OSError:
        monofont = ImageFont.load_default()
        unifont = ImageFont.load_default()
        unifont_sm = ImageFont.load_default()

    d = ImageDraw.Draw(img)

    # prompts C:\> top-left & bottom-right
    for (px, py), f in [((sc(40), sc(34)), monofont), ((sc(168), sc(200)), monofont)]:
        d.text((px, py), "C:\\>", fill=PROMPT + (230,), font=f)

    # multilingual glyphs around the globe
    glyphs = [
        ("文", sc(192), sc(70), unifont),
        ("あ", sc(178), sc(134), unifont),
        ("한", sc(180), sc(178), unifont),
        ("é", sc(118), sc(194), unifont_sm),
        ("6", sc(46), sc(168), unifont_sm),
        ("A", sc(42), sc(78), unifont),
    ]
    for ch, gx, gy, f in glyphs:
        d.text((gx, gy), ch, fill=ACCENT + (235,), font=f)

    # two opposing arrows
    d.polygon([
        (sc(90), sc(116)), (sc(78), sc(126)), (sc(90), sc(136)),
        (sc(90), sc(130)), (sc(96), sc(130)), (sc(96), sc(122)), (sc(90), sc(122)),
    ], fill=ACCENT + (235,))
    d.polygon([
        (sc(166), sc(116)), (sc(178), sc(126)), (sc(166), sc(136)),
        (sc(166), sc(130)), (sc(160), sc(130)), (sc(160), sc(122)), (sc(166), sc(122)),
    ], fill=ACCENT + (235,))

    # apply rounded-rect clip (cut corners)
    img.putalpha(clip)

    img.save(OUT, "PNG")
    print("wrote", OUT, img.size)

    # --- multi-size ICO ------------------------------------------------------
    ico = Image.new("RGB", (S, S))
    ico.paste(img, mask=img)
    sizes = [16, 24, 32, 48, 64, 128, 256, 512]
    ico.save(OUT_ICO, format="ICO", sizes=[(w, w) for w in sizes if w <= S])
    print("wrote", OUT_ICO)


if __name__ == "__main__":
    main()
