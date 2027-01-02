#!/usr/bin/env python3
"""Writes the pictures of docs/how-it-works.md, one SVG for each use case, and the drawing of the main way,
into docs/images/.

Run:  just diagrams

Python standard library only, no network. The output is deterministic: the same input gives the same bytes.
The numbers in a picture are the numbers of the steps of that case in docs/how-it-works.md:
change both together. A place of a step is the name of a box or of an arrow of the layout.
A solid line is released. A dashed line is planned.

Each picture paints its own background and follows the colour scheme of its reader (prefers-color-scheme),
so it reads on a light page and on a dark one.
"""
import html
import pathlib

OUT = pathlib.Path(__file__).resolve().parents[2] / "docs" / "images"

# The colours, for a light and for a dark page. ink is text, lines and arrows. "on-x" is the text on the fill x.
# atom is the fill of an atoom driver.
LIGHT = {"page": "#ffffff", "ink": "#17141a", "audit": "#1d45ad", "on-audit": "#ffffff",
         "quota": "#f2b400", "on-quota": "#17141a", "atom": "#cdebd9", "on-atom": "#17141a"}
DARK = {"page": "#19171c", "ink": "#f3f0f6", "audit": "#1a3a94", "on-audit": "#ffffff",
        "quota": "#e0a800", "on-quota": "#17141a", "atom": "#1f4d3a", "on-atom": "#f3f0f6"}
DIM = 0.7  # the opacity of a part that takes no part in a case; check_contrast holds it readable


def colours(c):
    return "".join([
        f'text{{fill:{c["ink"]}}}',
        f'.bg{{fill:{c["page"]}}}.box{{fill:{c["page"]};stroke:{c["ink"]}}}',
        "".join(f'.{n}{{fill:{c[n]}}}.on-{n}{{fill:{c["on-" + n]}}}' for n in ("audit", "quota", "atom")),
        f'.e{{stroke:{c["ink"]}}}.head{{fill:{c["ink"]}}}',
        # A number: an ink circle with a ring of the page colour, so that it shows on the page and on a coloured box.
        f'.bd circle{{fill:{c["ink"]};stroke:{c["page"]}}}.bd text{{fill:{c["page"]}}}',
    ])


STYLE = (
    "\nsvg{color-scheme:light dark}\n"
    'text{font:15px system-ui,-apple-system,"Segoe UI",sans-serif}\n'
    ".h{font-weight:800;font-size:17px}.l{font-size:14px}\n"
    f".box{{stroke-width:2}}.dash{{stroke-dasharray:7 5}}.dim{{opacity:{DIM}}}\n"
    ".e{fill:none;stroke-width:2}.hot .e{stroke-width:4.5}\n"
    ".bd circle{stroke-width:2}.bd text{font-weight:800;font-size:15px;text-anchor:middle}\n"
    f"{colours(LIGHT)}\n"
    f"@media (prefers-color-scheme:dark){{\n{colours(DARK)}\n}}\n"
)


def check_contrast():
    """Text has a contrast of at least 4.5 to 1 against what is behind it, and of 3 to 1 in a dimmed part."""
    def rgb(h):
        return [int(h[i:i + 2], 16) / 255 for i in (1, 3, 5)]

    def luminance(v):
        r, g, b = (x / 12.92 if x <= 0.04045 else ((x + 0.055) / 1.055) ** 2.4 for x in v)
        return 0.2126 * r + 0.7152 * g + 0.0722 * b

    def ratio(a, b):
        hi, lo = sorted((luminance(a), luminance(b)), reverse=True)
        return (hi + 0.05) / (lo + 0.05)

    for name, c in (("light", LIGHT), ("dark", DARK)):
        pairs = [("ink", "page"), ("page", "ink")] + [(f"on-{n}", n) for n in ("audit", "quota", "atom")]
        for fg, bg in pairs:
            for opacity, least in ((1, 4.5), (DIM, 3)):
                page = rgb(c["page"])
                f, b = ([opacity * x + (1 - opacity) * y for x, y in zip(rgb(c[k]), page)] for k in (fg, bg))
                if ratio(f, b) < least:
                    raise SystemExit(f"{name}: {fg} on {bg} at opacity {opacity}: {ratio(f, b):.2f}, below {least}")


def box(x, y, w, h, title, *rows, fill="", dashed=False):
    """A box. A row is a string (plain text) or (colour, string) for a coloured chip."""
    return dict(x=x, y=y, w=w, h=h, title=title, rows=rows, fill=fill, dashed=dashed)


def arrow(d, label="", at=(0, 0), both=False, dashed=False):
    return dict(d=d, label=label, at=at, both=both, dashed=dashed)


QUEUE_ROWS = ("NATS", "", "keeps each", "message", "until the", "writer says", "done")

# A layout: its size, its boxes, its arrows, and where the number of a step on an arrow goes
# (x, y, and the shift of each further number at the same place). On a box the numbers sit on its top edge.
BOTH = dict(
    size=(880, 372),
    boxes=dict(
        go=box(10, 24, 240, 150, "Product in Go", ("quota", "quota library"), ("audit", "audit library"), ("atom", "drivers: any store, NATS")),
        cnt=box(10, 238, 240, 96, "Counters (quota)", "used this period,", "in the product's store"),
        queue=box(306, 24, 112, 310, "Queue", *QUEUE_ROWS),
        writer=box(488, 24, 166, 130, "audit-writer", "checks,", "drops repeats", fill="audit"),
        seal=box(488, 238, 166, 96, "audit-seal", "seals and", "signs", fill="audit"),
        bucket=box(714, 24, 156, 150, "Log (bucket)", "usage log", "audit log", "signed points"),
        kms=box(714, 238, 156, 96, "Keys", "AWS KMS"),
    ),
    arrows=dict(
        count=arrow("M100 174V234", both=True),
        gosend=arrow("M250 70H302", "send", (261, 60)),
        take=arrow("M418 70H484", "take", (436, 60)),
        write=arrow("M654 70H710", "write", (662, 60)),
        seal=arrow("M571 154V234", both=True),
        keys=arrow("M654 286H710", both=True),
    ),
    badges=dict(count=(130, 206, 30, 0), gosend=(276, 88, 0, 30), take=(452, 88, 0, 30), write=(684, 88, 0, 30), seal=(601, 196, 30, 0)),
)

WRITE = dict(
    size=(900, 526),
    boxes=dict(
        go=box(10, 40, 220, 150, "Product in Go or Rust", ("audit", "audit library"), ("atom", "driver: NATS")),
        prod=box(10, 230, 220, 140, "Product", ("audit", "small client: planned"), "its own database:", "uses not sent yet"),
        bill=box(10, 420, 220, 84, "A person", "repairs a late use", "through the product"),
        recv=box(310, 230, 180, 120, "audit-receiver", "planned: checks", "who calls, builds", "the record", fill="audit", dashed=True),
        queue=box(540, 40, 110, 330, "Queue", *QUEUE_ROWS),
        writer=box(710, 40, 180, 144, "audit-writer", "checks,", "drops repeats", ("atom", "queue, store"), ("atom", "bucket: S3"), fill="audit"),
        bucket=box(710, 230, 180, 150, "Log (bucket)", "usage log", "audit log", "signed points", "quarantine", "writer's state"),
        seal=box(470, 420, 180, 90, "audit-seal", "seals, signs,", "pseudonyms", fill="audit"),
        kms=box(710, 420, 180, 90, "Keys", "AWS KMS"),
    ),
    arrows=dict(
        gosend=arrow("M230 80H536", "send", (352, 70)),
        report=arrow("M230 270H306", "report", (265, 260), dashed=True),
        send=arrow("M490 270H536", "send", (496, 260), dashed=True),
        take=arrow("M650 100H706", "take", (660, 90)),
        write=arrow("M800 184V226", "write", (813, 212)),
        seal=arrow("M710 170H680V450H654", both=True),
        keys=arrow("M650 490H706", both=True),
        gohide=arrow("M230 170H244V395H560V416"),
        hide=arrow("M400 350V392", "hide a name", (292, 418)),
    ),
    badges=dict(
        gosend=(420, 80, 30, 0), report=(285, 292, 0, 30), send=(515, 292, 0, 30), take=(678, 122, 0, 30), write=(775, 207, -30, 0),
        seal=(680, 300, 0, 30), keys=(680, 490, 0, 30), gohide=(420, 395, 30, 0), hide=(470, 395, 30, 0),
    ),
)

READ = dict(
    size=(900, 546),
    top=50,
    boxes=dict(
        bill=box(10, 80, 200, 90, "Billing", "asks for totals"),
        person=box(10, 240, 200, 90, "Auditor", "a person with a", "right to ask"),
        reader=box(270, 80, 190, 120, "Reader", "planned: answers", "and opens", fill="audit", dashed=True),
        index=box(500, 80, 170, 120, "Search index", "planned; can be", "rebuilt", dashed=True),
        indexer=box(710, 80, 180, 120, "Indexer", "planned: reads", "the log", fill="audit", dashed=True),
        seal=box(270, 300, 180, 110, "audit-seal", "seals, signs;", "opens for", "nobody yet", fill="audit"),
        writer=box(490, 300, 160, 110, "audit-writer", "writes the log", fill="audit"),
        bucket=box(710, 290, 180, 150, "Log (bucket)", "usage log", "audit log", "signed points", "quarantine"),
        kms=box(270, 470, 180, 80, "Keys", "AWS KMS"),
        verify=box(710, 496, 180, 80, "audit-writer verify", "checks a log", fill="audit"),
    ),
    arrows=dict(
        bread=arrow("M210 110H266", "totals", (218, 100), dashed=True),
        aread=arrow("M210 270H240V170H266", "ask", (208, 188), dashed=True),
        find=arrow("M460 120H496", dashed=True),
        fill=arrow("M710 120H674", dashed=True),
        toix=arrow("M800 290V204", "new entries", (812, 250), dashed=True),
        fetch=arrow("M710 320H680V250H440V204", "read the records", (520, 240), dashed=True),
        open=arrow("M340 200V296", "open", (352, 252), dashed=True),
        seal=arrow("M490 355H454", both=True),
        write=arrow("M650 380H706", "write", (660, 402)),
        keys=arrow("M360 410V466", both=True),
        check=arrow("M800 440V492", "check", (812, 472)),
    ),
    badges=dict(
        bread=(238, 132, 0, 30), aread=(240, 220, 0, 25), find=(478, 142, 0, 30), fill=(692, 142, 0, 30), toix=(800, 230, 0, 30),
        fetch=(480, 250, 30, 0), open=(340, 228, 0, 30), seal=(472, 380, 0, 30), write=(678, 356, 0, -30), keys=(360, 438, 30, 0),
        check=(775, 466, -30, 0),
    ),
)

# The drawing of the main way (the front page). No steps.
MAIN = dict(
    size=(990, 330),
    boxes=dict(
        product=box(10, 40, 170, 110, "Your product", ("audit", "audit library")),
        queue=box(220, 40, 100, 110, "Queue"),
        writer=box(360, 40, 180, 110, "audit-writer", "checks, drops", "repeats, writes", fill="audit"),
        log=box(580, 40, 160, 110, "Your storage", "the log"),
        auditor=box(780, 40, 200, 110, "Your auditor", "audit-writer verify"),
        seal=box(360, 210, 180, 100, "audit-seal", "holds the keys,", "encrypts and", "signs", fill="audit"),
        witness=box(580, 210, 160, 100, "Witness", "planned: signs", "the log too", dashed=True),
    ),
    arrows=dict(
        a=arrow("M180 95H216"),
        b=arrow("M320 95H356"),
        c=arrow("M540 95H576"),
        d=arrow("M740 95H776"),
        s=arrow("M450 150V206", both=True),
        w=arrow("M660 206V154", dashed=True),
    ),
    badges={},
)

PROVE = dict(
    size=(900, 390),
    boxes=dict(
        writer=box(10, 40, 180, 100, "audit-writer", "writes the log", fill="audit"),
        seal=box(10, 220, 180, 100, "audit-seal", "signs the log", fill="audit"),
        log=box(260, 40, 180, 150, "Log (bucket)", "usage log", "audit log", "signed points"),
        copy=box(520, 40, 150, 100, "A copy", "the files of", "one log"),
        verify=box(700, 40, 190, 100, "Your computer", "audit-writer", "verify", fill="audit"),
        key=box(700, 220, 190, 100, "Public key", "of the log, from", "a second way"),
        witness=box(260, 260, 180, 100, "Witness", "planned: signs", "the same points", dashed=True),
    ),
    arrows=dict(
        write=arrow("M190 90H256", "write", (200, 80)),
        sign=arrow("M100 220V144", "sign", (110, 185)),
        take=arrow("M440 90H516", "copy", (460, 80)),
        check=arrow("M670 90H696"),
        key=arrow("M795 220V144"),
        cosign=arrow("M350 260V194", dashed=True),
    ),
    badges=dict(take=(478, 112, 0, 30), check=(683, 112, 0, 30), key=(795, 182, 0, 30), cosign=(350, 228, 0, 30)),
)

LEAVE = dict(
    size=(900, 330),
    boxes=dict(
        lst=box(10, 40, 200, 100, "Reviewed list", "names the customer", "who left"),
        seal=box(300, 40, 220, 100, "audit-seal", "refuses that", "customer's keys", fill="audit"),
        store=box(660, 40, 230, 100, "Store of keys", "planned: the keys", "are deleted", dashed=True),
        writer=box(300, 200, 220, 100, "audit-writer", "writes the log", fill="audit"),
        log=box(660, 200, 230, 100, "Log (bucket)", "stays whole and", "can be checked"),
    ),
    arrows=dict(
        read=arrow("M210 90H296", "read", (235, 80)),
        delete=arrow("M520 90H656", "delete", (565, 80), dashed=True),
        write=arrow("M520 250H656", "write", (570, 240)),
    ),
    badges=dict(read=(253, 112, 0, 30), delete=(588, 112, 0, 30), write=(588, 272, 30, 0)),
)

# slug, layout, title, what the picture shows, lit boxes, the place of each step, lit arrows beyond those
CASES = [
    ("limited-and-billed", BOTH, "Limited and billed",
     "A Go product asks quota, then sends a usage record through a queue to audit-writer, which has audit-seal seal it and writes the usage log.",
     "go cnt queue writer seal bucket kms", "go count go gosend take seal write", "keys"),
    ("product-reports", WRITE, "A product reports a use",
     "A product's thin client reports to audit-receiver, which is planned. The receiver puts the message in the queue and audit-writer writes it.",
     "prod recv queue writer seal kms bucket", "prod report send take write", "seal keys"),
    ("sign-in", WRITE, "Someone signs in",
     "A product asks audit-seal for a pseudonym, sends the record through the queue, and audit-writer writes it to the audit log.",
     "go queue writer seal kms bucket", "go gohide gosend take write", "seal keys"),
    ("same-twice", WRITE, "The same message comes twice",
     "A product sends a use again with the same id, and audit-writer keeps it once.",
     "go queue writer bucket", "go gosend writer bucket", "take write"),
    ("wrong-message", WRITE, "A message is wrong",
     "audit-writer takes a faulty message from the queue and puts it into quarantine in the bucket.",
     "queue writer seal bucket", "take write queue bucket", "seal"),
    ("late-use", WRITE, "A use is reported late",
     "A product sends a use that it kept in its database, or a person repairs one that is too old.",
     "go bill queue writer bucket", "go gosend writer bill bucket", "take write"),
    ("writer-or-queue-down", WRITE, "The writer or the queue is down",
     "The queue keeps messages while audit-writer is down. When the queue is down, products cannot send.",
     "go queue writer", "queue take gosend go", ""),
    ("make-the-bill", READ, "Make the bill",
     "Billing asks the reader for totals. The reader reads the usage log and has audit-seal open the records.",
     "bill reader bucket seal kms", "bread fetch open reader bill", "keys"),
    ("auditor-searches", READ, "An auditor searches",
     "An indexer fills a search index from the log. The auditor asks the reader, which searches the index and opens the record.",
     "person reader index indexer bucket seal kms", "toix fill aread find fetch open", "keys"),
    ("prove-the-log", PROVE, "Prove that the log was not changed",
     "audit-writer verify checks a copy of the log with its public key. A witness, which is planned, would sign the same points.",
     "writer seal log copy verify key witness", "take check key witness", "write sign cosign"),
    ("customer-leaves", LEAVE, "A customer leaves",
     "A reviewed list tells audit-seal to refuse the customer's keys. Deleting the keys is planned. The log stays whole.",
     "lst seal store writer log", "read delete write", ""),
    ("main-way", MAIN, "The main way of a record",
     "Your product, with the audit library inside, hands a record to a queue. audit-writer checks it, has audit-seal encrypt and sign, "
     "and writes it to the log in your storage. Your auditor checks the log with audit-writer verify. A witness that also signs the log is planned.",
     "product queue writer log auditor seal witness", "", ""),
]


def esc(s):
    return html.escape(s, quote=True)


def text(x, y, s, cls=""):
    return f'<text x="{x}" y="{y}" class="{cls}">{esc(s)}</text>' if s else ""


def draw_box(b, dim):
    x, y, w, h, fill = b["x"], b["y"], b["w"], b["h"], b["fill"]
    cls = "box" + (" dash" if b["dashed"] else "")
    on = f"on-{fill}" if fill else ""
    out = [f'<g class="{"dim" if dim else "lit"}">', f'<rect class="{cls}" x="{x}" y="{y}" width="{w}" height="{h}"/>']
    if fill:
        out.append(f'<rect class="{fill}" x="{x + 2}" y="{y + 2}" width="{w - 4}" height="{h - 4}"/>')
    out.append(text(x + 12, y + 27, b["title"], ("h " + on).strip()))
    ry = y + 36
    for row in b["rows"]:
        if isinstance(row, tuple):
            colour, label = row
            out.append(f'<rect class="{colour}" x="{x + 10}" y="{ry}" width="{w - 20}" height="26"/>')
            out.append(text(x + 17, ry + 18, label, f"l on-{colour}"))
            ry += 31
        else:
            out.append(text(x + 12, ry + 13, row, on))
            ry += 20
    out.append("</g>")
    return "".join(out)


def head(tip, before):
    """The head of an arrow that ends at tip and comes from the direction of before."""
    (x, y), (px, py) = tip, before
    dx = (x > px) - (x < px)
    dy = (y > py) - (y < py)
    bx, by = x - 11 * dx, y - 11 * dy
    return f'<path class="head" d="M{x} {y}L{bx - 6 * dy} {by - 6 * dx}L{bx + 6 * dy} {by + 6 * dx}Z"/>'


def points(d):
    """The points of a path of M, H and V commands."""
    pts, cmds = [], []
    for c in d:
        if c in "MHV":
            cmds.append([c, ""])
        else:
            cmds[-1][1] += c
    for c, arg in cmds:
        if c == "M":
            pts.append(tuple(int(v) for v in arg.split()))
        elif c == "H":
            pts.append((int(arg), pts[-1][1]))
        else:
            pts.append((pts[-1][0], int(arg)))
    return pts


def draw_arrow(a, hot):
    pts = points(a["d"])
    dash = " dash" if a["dashed"] else ""
    state = "" if hot is None else ("hot" if hot else "dim")
    out = [f'<g class="{state}">', f'<path class="e{dash}" d="{a["d"]}"/>', head(pts[-1], pts[-2])]
    if a["both"]:
        out.append(head(pts[0], pts[1]))
    out.append(text(a["at"][0], a["at"][1], a["label"], "l"))
    out.append("</g>")
    return "".join(out)


def picture(layout, title, desc, lit, places, more):
    lit, places = lit.split(), places.split()
    hot = {p for p in places if p in layout["arrows"]} | set(more.split())
    body = []
    # Dimmed arrows first, so that a hot arrow is on top of a dimmed one that shares its way.
    for name, a in sorted(layout["arrows"].items(), key=lambda kv: kv[0] in hot):
        body.append(draw_arrow(a, name in hot if places else None))
    for name, b in layout["boxes"].items():
        body.append(draw_box(b, name not in lit))
    seen = {}
    for number, place in enumerate(places, 1):
        k = seen[place] = seen.get(place, -1) + 1
        if place in layout["boxes"]:
            b = layout["boxes"][place]
            x, y, dx, dy = b["x"] + b["w"] - 14, b["y"], -29, 0
        else:
            x, y, dx, dy = layout["badges"][place]
        body.append(f'<g class="bd" transform="translate({x + k * dx} {y + k * dy})"><circle r="13"/><text y="5">{number}</text></g>')
    w, h = layout["size"]
    top = layout.get("top", 0)
    return (f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 {top} {w} {h}" width="{w}" height="{h}" role="img" aria-labelledby="t d">\n'
            f'<title id="t">{esc(title)}</title>\n<desc id="d">{esc(desc)}</desc>\n'
            f'<style>{STYLE}</style>\n<rect class="bg" y="{top}" width="{w}" height="{h}"/>\n' + "\n".join(body) + "\n</svg>\n")


def main():
    check_contrast()
    OUT.mkdir(parents=True, exist_ok=True)
    for slug, layout, title, desc, lit, places, more in CASES:
        (OUT / f"{slug}.svg").write_text(picture(layout, title, desc, lit, places, more), encoding="utf-8", newline="\n")


if __name__ == "__main__":
    main()
