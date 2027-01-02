#!/usr/bin/env python3
"""Writes the pictures of docs/how-it-works.md, one SVG for each use case, and the drawing of the main way,
into docs/images/.

Run:  just diagrams

Python standard library only, no network. The output is deterministic: the same input gives the same bytes.
The numbers in a picture are the numbers of the steps of that case in docs/how-it-works.md:
change both together. A place of a step is the name of a box or of an arrow of the layout.
A solid line is released. A dashed line is planned.

Each picture has two forms with the same words and step numbers: <name>.svg, wide, and <name>-upright.svg,
360 units wide for a narrow screen.

The files can be put inline into a page. The root element has an id of its own, and every rule begins with it.
The colours are custom properties named --dg-*, set in <style data-standalone>, which follows
prefers-color-scheme. A page that sets the colours itself removes that element.
"""
import html
import pathlib
import re
import xml.etree.ElementTree

OUT = pathlib.Path(__file__).resolve().parents[2] / "docs" / "images"

# The colours by role, for a light and for a dark page. Each is the custom property --dg-<role>.
#   page: the background of the picture.          text: words.
#   line: arrows and their heads.                 box, box-line: a box and its border.
#   planned-line: the dashed border or arrow of a planned part.
#   strong, strong-text: a part of audit.         neighbour, neighbour-text: a part of quota.
#   driver, driver-text: a driver of atom.        step, step-text, step-ring: the circle of a step number.
LIGHT = {"page": "#ffffff", "text": "#17141a", "line": "#17141a", "box": "#ffffff", "box-line": "#17141a",
         "planned-line": "#17141a", "strong": "#1d45ad", "strong-text": "#ffffff", "neighbour": "#f2b400",
         "neighbour-text": "#17141a", "driver": "#cdebd9", "driver-text": "#17141a", "step": "#17141a",
         "step-text": "#ffffff", "step-ring": "#ffffff"}
DARK = {"page": "#19171c", "text": "#f3f0f6", "line": "#f3f0f6", "box": "#19171c", "box-line": "#f3f0f6",
        "planned-line": "#f3f0f6", "strong": "#1a3a94", "strong-text": "#ffffff", "neighbour": "#e0a800",
        "neighbour-text": "#17141a", "driver": "#1f4d3a", "driver-text": "#f3f0f6", "step": "#f3f0f6",
        "step-text": "#19171c", "step-ring": "#19171c"}
# The fill of a box or of a chip in a layout, and its role.
FILLS = {"audit": "strong", "quota": "neighbour", "atom": "driver"}
DIM = 0.7  # the opacity of a part that takes no part in a case; check_contrast holds it readable

# Font sizes in units of the viewBox: a title of a box, the rows, the small words (chips, arrows, step numbers).
WIDE_FONTS = (17, 16.2, 16.2)
UPRIGHT_FONTS = (16, 14, 13)


def colour_rules(root):
    """The definitions of the colours, which a page may replace with its own."""
    def block(c):
        return root + "{" + "".join(f"--dg-{k}:{v};" for k, v in c.items()) + "}"

    return (f"\n{root}{{color-scheme:light dark}}\n{block(LIGHT)}\n"
            f"@media (prefers-color-scheme:dark){{\n{block(DARK)}\n}}\n")


def shape_rules(root, fonts):
    """Every other rule. Each selector begins with the id of the root element."""
    title, row, small = fonts
    rules = [
        ("text", f'fill:var(--dg-text);font:{row}px system-ui,-apple-system,"Segoe UI",sans-serif'),
        (".dg-h", f"font-weight:800;font-size:{title}px"),
        (".dg-l", f"font-size:{small}px"),
        (".dg-bg", "fill:var(--dg-page)"),
        (".dg-box", "fill:var(--dg-box);stroke:var(--dg-box-line);stroke-width:2"),
        (".dg-box.dg-dash", "stroke:var(--dg-planned-line);stroke-dasharray:7 5"),
        *((f".dg-{r}", f"fill:var(--dg-{r})") for r in FILLS.values()),
        *((f".dg-on-{r}", f"fill:var(--dg-{r}-text)") for r in FILLS.values()),
        (".dg-e", "fill:none;stroke:var(--dg-line);stroke-width:2"),
        (".dg-e.dg-dash", "stroke:var(--dg-planned-line);stroke-dasharray:7 5"),
        (".dg-head", "fill:var(--dg-line)"),
        (".dg-head.dg-dash", "fill:var(--dg-planned-line)"),
        (".dg-hot .dg-e", "stroke-width:4.5"),
        (".dg-dim", f"opacity:{DIM}"),
        (".dg-bd circle", "fill:var(--dg-step);stroke:var(--dg-step-ring);stroke-width:2"),
        (".dg-bd text", f"fill:var(--dg-step-text);font-weight:800;font-size:{small}px;text-anchor:middle"),
    ]
    return "\n" + "".join(f"{root} {selector}{{{body}}}\n" for selector, body in rules)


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

    pairs = [("text", "page"), ("text", "box"), ("step-text", "step")] + [(f"{r}-text", r) for r in FILLS.values()]
    for name, c in (("light", LIGHT), ("dark", DARK)):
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
        queue=box(539, 40, 112, 330, "Queue", *QUEUE_ROWS),
        writer=box(710, 40, 180, 144, "audit-writer", "checks,", "drops repeats", ("atom", "queue, store"), ("atom", "bucket: S3"), fill="audit"),
        bucket=box(710, 230, 180, 150, "Log (bucket)", "usage log", "audit log", "signed points", "quarantine", "writer's state"),
        seal=box(470, 420, 180, 90, "audit-seal", "seals, signs,", "pseudonyms", fill="audit"),
        kms=box(710, 420, 180, 90, "Keys", "AWS KMS"),
    ),
    arrows=dict(
        gosend=arrow("M230 80H535", "send", (352, 70)),
        report=arrow("M230 270H306", "report", (244, 260), dashed=True),
        send=arrow("M490 270H535", "send", (496, 260), dashed=True),
        take=arrow("M651 100H706", "take", (660, 90)),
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
        verify=box(690, 496, 206, 80, "audit-writer verify", "checks a log", fill="audit"),
    ),
    arrows=dict(
        bread=arrow("M210 110H266", "totals", (218, 100), dashed=True),
        aread=arrow("M210 270H240V170H266", "ask", (208, 188), dashed=True),
        find=arrow("M460 120H496", dashed=True),
        fill=arrow("M710 120H674", dashed=True),
        toix=arrow("M800 290V204", "new entries", (805, 264), dashed=True),
        fetch=arrow("M710 320H680V250H440V204", "read the records", (520, 240), dashed=True),
        open=arrow("M340 200V296", "open", (352, 262), dashed=True),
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

def upright(wide, size, boxes, arrows, badges):
    """The upright form of a layout: the same boxes, arrows and words at other places.

    boxes: name -> (x, y, w, h), with rows=... and title=... where the words break into other lines.
    arrows: name -> (path, place of the label). badges: name -> (x, y, dx, dy), as in a wide layout."""
    out_boxes = {}
    for name, b in wide["boxes"].items():
        place, changes = boxes[name][:4], (boxes[name][4] if len(boxes[name]) > 4 else {})
        out_boxes[name] = dict(b, x=place[0], y=place[1], w=place[2], h=place[3], **changes)
    out_arrows = {name: dict(a, d=arrows[name][0], at=arrows[name][1]) for name, a in wide["arrows"].items()}
    return dict(size=size, boxes=out_boxes, arrows=out_arrows, badges=badges, upright=True)


UPRIGHT = [
    (BOTH, upright(
        BOTH, (360, 750),
        boxes=dict(
            go=(10, 30, 230, 135), cnt=(10, 225, 230, 80),
            queue=(10, 350, 340, 100, dict(rows=("NATS", "keeps each message until the", "writer says done"))),
            writer=(10, 500, 160, 90), seal=(200, 500, 150, 90), bucket=(10, 640, 160, 100), kms=(200, 640, 150, 70),
        ),
        arrows=dict(
            count=("M120 165V221", (0, 0)), gosend=("M240 100H300V346", (308, 220)), take=("M90 450V496", (112, 478)),
            write=("M90 590V636", (112, 618)), seal=("M170 545H196", (0, 0)), keys=("M275 590V636", (0, 0)),
        ),
        badges=dict(count=(150, 193, 0, 30), gosend=(300, 260, 0, 30), take=(90, 472, 0, 30), write=(90, 612, 0, 30),
                    seal=(275, 500, -30, 0)),
    )),
    (WRITE, upright(
        WRITE, (360, 940),
        boxes=dict(
            go=(10, 30, 150, 125, dict(title=("Product in", "Go or Rust"))), prod=(170, 30, 180, 125),
            recv=(170, 200, 180, 100),
            queue=(10, 390, 140, 140, dict(rows=("NATS", "keeps each", "message until", "the writer", "says done"))),
            writer=(10, 580, 150, 150), seal=(200, 580, 150, 90), kms=(200, 710, 150, 70), bucket=(10, 780, 150, 145),
            bill=(185, 830, 165, 90),
        ),
        arrows=dict(
            gosend=("M80 155V386", (92, 284)), report=("M260 155V196", (284, 182)), send=("M230 300V340H120V386", (242, 330)),
            take=("M80 530V576", (102, 558)), write=("M80 730V776", (102, 758)), seal=("M160 625H196", (0, 0)),
            keys=("M275 670V706", (0, 0)), gohide=("M160 100H165V555H275V576", (0, 0)), hide=("M320 300V576", (232, 470)),
        ),
        badges=dict(
            gosend=(80, 320, 0, 30), report=(260, 178, 0, 30), send=(190, 340, -30, 0), take=(80, 552, 0, 30),
            write=(80, 752, 0, 30), seal=(181, 600, 0, 30), keys=(275, 690, 30, 0), gohide=(220, 555, 30, 0),
            hide=(320, 520, 0, 30),
        ),
    )),
    (READ, upright(
        READ, (360, 800),
        boxes=dict(
            bill=(10, 20, 160, 70), person=(200, 20, 150, 85), reader=(10, 130, 160, 90), index=(200, 130, 150, 90),
            indexer=(200, 280, 150, 90), seal=(10, 370, 150, 110), bucket=(200, 440, 150, 130), kms=(10, 550, 150, 70),
            writer=(200, 620, 150, 70), verify=(10, 710, 210, 70),
        ),
        arrows=dict(
            bread=("M90 90V126", (112, 112)), aread=("M230 105V118H120V126", (236, 122)), find=("M170 175H196", (0, 0)),
            fill=("M275 280V224", (0, 0)), toix=("M275 440V374", (278, 432)), fetch=("M200 455H185V255H130V224", (62, 274)),
            open=("M30 220V366", (38, 330)), seal=("M160 460H172V655H196", (0, 0)), write=("M275 620V574", (285, 600)),
            keys=("M60 480V546", (0, 0)), check=("M350 520H354V745H224", (268, 735)),
        ),
        badges=dict(
            bread=(90, 108, 0, 30), aread=(190, 118, 30, 0), find=(183, 175, 0, 30), fill=(275, 252, 0, 30),
            toix=(275, 398, 0, 30), fetch=(185, 355, 0, 30), open=(30, 265, 0, 30), seal=(172, 570, 0, 30),
            write=(275, 598, -30, 0), keys=(60, 515, 30, 0), check=(340, 745, -30, 0),
        ),
    )),
    (MAIN, upright(
        MAIN, (360, 480),
        boxes=dict(
            product=(10, 10, 220, 70), queue=(10, 110, 220, 40), writer=(10, 180, 160, 90), seal=(200, 180, 150, 100),
            log=(10, 300, 160, 70), witness=(200, 300, 150, 80), auditor=(10, 400, 220, 70),
        ),
        arrows=dict(
            a=("M90 80V106", (0, 0)), b=("M90 150V176", (0, 0)), c=("M90 270V296", (0, 0)), d=("M90 370V396", (0, 0)),
            s=("M170 225H196", (0, 0)), w=("M200 335H174", (0, 0)),
        ),
        badges={},
    )),
    (PROVE, upright(
        PROVE, (360, 590),
        boxes=dict(
            writer=(10, 20, 150, 70), seal=(200, 20, 150, 70), log=(10, 140, 160, 125), witness=(210, 150, 140, 80),
            copy=(10, 320, 170, 90), verify=(10, 470, 170, 90), key=(210, 470, 140, 100),
        ),
        arrows=dict(
            write=("M85 90V136", (95, 118)), sign=("M200 55H164", (168, 44)), take=("M85 265V316", (108, 296)),
            check=("M85 410V466", (0, 0)), key=("M210 515H184", (0, 0)), cosign=("M210 190H174", (0, 0)),
        ),
        badges=dict(take=(85, 290, 0, 30), check=(85, 438, 0, 30)),
    )),
    (LEAVE, upright(
        LEAVE, (360, 670),
        boxes=dict(
            lst=(10, 20, 220, 85), seal=(10, 165, 220, 85), store=(10, 310, 220, 85), writer=(10, 440, 220, 70),
            log=(10, 570, 220, 85),
        ),
        arrows=dict(read=("M90 105V161", (112, 138)), delete=("M90 250V306", (112, 283)), write=("M90 510V566", (112, 543))),
        badges=dict(read=(90, 132, 0, 30), delete=(90, 277, 0, 30), write=(90, 537, 0, 30)),
    )),
]

# slug, layout, title, lit boxes, the place of each step, lit arrows beyond those
CASES = [
    ("limited-and-billed", BOTH, "Limited and billed",
     "go cnt queue writer seal bucket kms", "go count go gosend take seal write", "keys"),
    ("product-reports", WRITE, "A product reports a use",
     "prod recv queue writer seal kms bucket", "prod report send take write", "seal keys"),
    ("sign-in", WRITE, "Someone signs in",
     "go queue writer seal kms bucket", "go gohide gosend take write", "seal keys"),
    ("same-twice", WRITE, "The same message comes twice",
     "go queue writer bucket", "go gosend writer bucket", "take write"),
    ("wrong-message", WRITE, "A message is wrong",
     "queue writer seal bucket", "take write queue bucket", "seal"),
    ("late-use", WRITE, "A use is reported late",
     "go bill queue writer bucket", "go gosend writer bill bucket", "take write"),
    ("writer-or-queue-down", WRITE, "The writer or the queue is down",
     "go queue writer", "queue take gosend go", ""),
    ("make-the-bill", READ, "Make the bill",
     "bill reader bucket seal kms", "bread fetch open reader bill", "keys"),
    ("auditor-searches", READ, "An auditor searches",
     "person reader index indexer bucket seal kms", "toix fill aread find fetch open", "keys"),
    ("prove-the-log", PROVE, "Prove that the log was not changed",
     "writer seal log copy verify key witness", "take check key witness", "write sign cosign"),
    ("customer-leaves", LEAVE, "A customer leaves",
     "lst seal store writer log", "read delete write", ""),
    ("main-way", MAIN, "The main way of a record",
     "product queue writer log auditor seal witness", "", ""),
]


def esc(s):
    return html.escape(s, quote=True)


def text(x, y, s, cls=""):
    attr = f' class="{cls}"' if cls else ""
    return f'<text x="{x}" y="{y}"{attr}>{esc(s)}</text>' if s else ""


def title_lines(b):
    return b["title"] if isinstance(b["title"], tuple) else (b["title"],)


def draw_box(b, dim):
    x, y, w, h, fill = b["x"], b["y"], b["w"], b["h"], b["fill"]
    cls = "dg-box" + (" dg-dash" if b["dashed"] else "")
    on = f"dg-on-{FILLS[fill]}" if fill else ""
    out = [f'<g class="{"dg-dim" if dim else "dg-lit"}">', f'<rect class="{cls}" x="{x}" y="{y}" width="{w}" height="{h}"/>']
    if fill:
        out.append(f'<rect class="dg-{FILLS[fill]}" x="{x + 2}" y="{y + 2}" width="{w - 4}" height="{h - 4}"/>')
    titles = title_lines(b)
    for i, line in enumerate(titles):
        out.append(text(x + 12, y + 27 + 20 * i, line, ("dg-h " + on).strip()))
    ry = y + 36 + 20 * (len(titles) - 1)
    for row in b["rows"]:
        if isinstance(row, tuple):
            colour, label = row
            out.append(f'<rect class="dg-{FILLS[colour]}" x="{x + 10}" y="{ry}" width="{w - 20}" height="26"/>')
            out.append(text(x + 17, ry + 18, label, f"dg-l dg-on-{FILLS[colour]}"))
            ry += 31
        else:
            out.append(text(x + 12, ry + 13, row, on))
            ry += 20
    out.append("</g>")
    return "".join(out)


def head(tip, before, dash):
    """The head of an arrow that ends at tip and comes from the direction of before."""
    (x, y), (px, py) = tip, before
    dx = (x > px) - (x < px)
    dy = (y > py) - (y < py)
    bx, by = x - 11 * dx, y - 11 * dy
    return f'<path class="dg-head{dash}" d="M{x} {y}L{bx - 6 * dy} {by - 6 * dx}L{bx + 6 * dy} {by + 6 * dx}Z"/>'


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
    dash = " dg-dash" if a["dashed"] else ""
    state = "dg-plain" if hot is None else ("dg-hot" if hot else "dg-dim")
    out = [f'<g class="{state}">', f'<path class="dg-e{dash}" d="{a["d"]}"/>', head(pts[-1], pts[-2], dash)]
    if a["both"]:
        out.append(head(pts[0], pts[1], dash))
    out.append(text(a["at"][0], a["at"][1], a["label"], "dg-l"))
    out.append("</g>")
    return "".join(out)


def picture(ident, layout, title, lit, places, more):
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
        body.append(f'<g class="dg-bd" transform="translate({x + k * dx} {y + k * dy})"><circle r="13"/><text y="5">{number}</text></g>')
    w, h = layout["size"]
    top = layout.get("top", 0)
    root = "#" + ident
    fonts = UPRIGHT_FONTS if layout.get("upright") else WIDE_FONTS
    return (f'<svg xmlns="http://www.w3.org/2000/svg" id="{ident}" viewBox="0 {top} {w} {h}" width="{w}" height="{h}" '
            f'role="img" aria-labelledby="{ident}-title">\n'
            f'<title id="{ident}-title">{esc(title)}</title>\n'
            f'<style data-standalone="">{colour_rules(root)}</style>\n<style>{shape_rules(root, fonts)}</style>\n'
            f'<rect class="dg-bg" y="{top}" width="{w}" height="{h}"/>\n' + "\n".join(body) + "\n</svg>\n")


def width_of(s, size, bold):
    """An estimate of the width of a text: the average width of a letter of the system fonts, a little on the generous side."""
    return len(s) * size * (0.57 if bold else 0.53)


def check_fit(name, layout):
    """No text goes over the edge of its box, and no label of an arrow over the edge of the picture."""
    title, row, small = UPRIGHT_FONTS if layout.get("upright") else WIDE_FONTS
    if layout.get("upright") and (layout["size"][0] != 360 or small < 12):
        raise SystemExit(f"{name}: an upright picture is 360 units wide with words of 12 units or more")
    for box_name, b in layout["boxes"].items():
        lines = [(12, line, title, True) for line in title_lines(b)]
        lines += [(17, r[1], small, False) if isinstance(r, tuple) else (12, r, row, False) for r in b["rows"]]
        for indent, line, size, bold in lines:
            if indent + width_of(line, size, bold) > b["w"] - (12 if indent == 17 else 4):
                raise SystemExit(f"{name}: {box_name}: {line!r} is wider than its box")
        height = 36 + 20 * (len(title_lines(b)) - 1) + sum(31 if isinstance(r, tuple) else 20 for r in b["rows"])
        if height - 4 > b["h"]:
            raise SystemExit(f"{name}: {box_name}: the rows are higher than the box")
    for a in layout["arrows"].values():
        if a["label"] and a["at"][0] + width_of(a["label"], small, False) > layout["size"][0]:
            raise SystemExit(f"{name}: the label {a['label']!r} is over the edge of the picture")


def steps_and_words(svg):
    steps = sorted(int(n) for n in re.findall(r'<text y="5">(\d+)</text>', svg))
    words = sorted(w for t in re.findall(r'<text x="[^"]*" y="[^"]*"[^>]*>([^<]*)</text>', svg) for w in t.split())
    return steps, words


def check_file(ident, svg):
    """The rules for a picture that is put inline into a page."""
    def fail(what):
        raise SystemExit(f"{ident}: {what}")

    try:
        xml.etree.ElementTree.fromstring(svg)  # as a file of its own it must be well-formed XML
    except xml.etree.ElementTree.ParseError as e:
        fail(f"not well-formed XML: {e}")
    ids = re.findall(r'\sid="([^"]*)"', svg)
    if len(ids) != len(set(ids)) or not all(i == ident or i.startswith(ident + "-") for i in ids):
        fail("an id is not of this file alone")
    styles = re.findall(r"<style([^>]*)>(.*?)</style>", svg, re.S)
    if [attrs for attrs, _ in styles] != [' data-standalone=""', ""]:
        fail('the file needs one <style data-standalone=""> and one other <style>')
    for line in filter(None, styles[1][1].split("\n")):
        selectors = line.split("{")[0].split(",")
        if line.startswith("@") or not all(x.startswith(f"#{ident} ") for x in selectors) or "--dg-" in line.replace("var(--dg-", ""):
            fail(f"a rule that does not begin with the id, or that defines a colour: {line}")
        if re.search(r"#[0-9a-fA-F]{6}\b", line):
            fail(f"a colour that is not a custom property: {line}")
    rest = svg.replace('xmlns="http://www.w3.org/2000/svg"', "")
    for bad in ("<script", "<foreignObject", "href", "://", "url(", "@import", ' style="'):
        if bad in rest:
            fail(f"{bad} is not allowed")


def main():
    check_contrast()
    OUT.mkdir(parents=True, exist_ok=True)
    for slug, layout, title, lit, places, more in CASES:
        narrow = next(u for wide, u in UPRIGHT if wide is layout)
        made = {}
        for name, form in ((slug, layout), (slug + "-upright", narrow)):
            check_fit(name, form)
            ident = "dg-" + name
            made[name] = picture(ident, form, title, lit, places, more)
            check_file(ident, made[name])
        wide_svg, upright_svg = made.values()
        if steps_and_words(wide_svg) != steps_and_words(upright_svg):
            raise SystemExit(f"{slug}: the upright form has other step numbers or words than the wide one")
        for name, svg in made.items():
            (OUT / f"{name}.svg").write_text(svg, encoding="utf-8", newline="\n")


if __name__ == "__main__":
    main()
