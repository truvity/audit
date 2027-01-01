#!/usr/bin/env python3
"""Writes the pictures of docs/how-it-works.md, one SVG for each use case, into docs/images/.

Run:  just diagrams

Python standard library only, no network. The output is deterministic: the same input gives the same bytes.
The numbers in a picture are the numbers of the steps of that case in docs/how-it-works.md:
change both together. A place of a step is the name of a box or of an arrow of the layout.
"""
import html
import pathlib

OUT = pathlib.Path(__file__).resolve().parents[2] / "docs" / "images"

STYLE = """
text{fill:#0b0f0d;font:15px system-ui,-apple-system,"Segoe UI",sans-serif}
.h{font-weight:800;font-size:17px}.on{fill:#04140d}.l{font-size:14px}
.bg{fill:#fff}.box{fill:#fff;stroke:#0b0f0d;stroke-width:2}
.audit{fill:#00a86b}.quota{fill:#ffd23f}.atom{fill:#ffd6e0}
.dash{stroke-dasharray:7 5}.dim{opacity:.3}
.e{fill:none;stroke:#0b0f0d;stroke-width:2.5}.head{fill:#0b0f0d}
.hot .e{stroke:#d81b55;stroke-width:4}.hot .head{fill:#d81b55}
.bd circle{fill:#d81b55;stroke:#fff;stroke-width:2}.bd text{fill:#fff;font-weight:800;font-size:15px;text-anchor:middle}
@media (prefers-color-scheme:dark){
text{fill:#eef7f2}.on{fill:#04140d}
.bg{fill:#04140d}.box{fill:#04140d;stroke:#cfe3d8}
.audit{fill:#00a86b}.quota{fill:#ffd23f}.atom{fill:#ffd6e0}
.e{stroke:#cfe3d8}.head{fill:#cfe3d8}
.hot .e{stroke:#ff7d9f}.hot .head{fill:#ff7d9f}
}
"""


def box(x, y, w, h, title, *rows, fill="", dashed=False):
    """A box. A row is a string (plain text) or (colour, string) for a coloured chip."""
    return dict(x=x, y=y, w=w, h=h, title=title, rows=rows, fill=fill, dashed=dashed)


def arrow(d, label="", at=(0, 0), both=False):
    return dict(d=d, label=label, at=at, both=both)


QUEUE_ROWS = ("NATS", "", "keeps each", "message", "until the", "writer says", "done")

# A layout: its size, its boxes, its arrows, and where the number of a step on an arrow goes
# (x, y, and the shift of each further number at the same place). On a box the numbers sit on its top edge.
BOTH = dict(
    size=(880, 372),
    boxes=dict(
        go=box(10, 24, 240, 150, "Product in Go", ("quota", "quota library"), ("audit", "emitter library"), ("atom", "drivers: any store, NATS")),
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
        go=box(10, 40, 220, 150, "Product in Go or Rust", ("audit", "emitter library"), ("atom", "driver: NATS")),
        prod=box(10, 230, 220, 140, "Any other product", "not in Go or Rust", "its own database:", "uses not sent yet"),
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
        report=arrow("M230 270H306", "report", (265, 260)),
        send=arrow("M490 270H536", "send", (496, 260)),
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
        verify=box(710, 496, 180, 80, "audit verify", "planned", fill="audit", dashed=True),
    ),
    arrows=dict(
        bread=arrow("M210 110H266", "totals", (218, 100)),
        aread=arrow("M210 270H240V170H266", "ask", (208, 188)),
        find=arrow("M460 120H496"),
        fill=arrow("M710 120H674"),
        toix=arrow("M800 290V204", "new entries", (812, 250)),
        fetch=arrow("M710 320H680V250H440V204", "read the records", (520, 240)),
        open=arrow("M340 200V296", "open", (352, 252)),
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

# slug, layout, title, what the picture shows, lit boxes, the place of each step, lit arrows beyond those
CASES = [
    ("limited-and-billed", BOTH, "Limited and billed",
     "A Go product asks quota, then sends a usage record through a queue to audit-writer, which has audit-seal seal it and writes the usage log.",
     "go cnt queue writer seal bucket kms", "go count go gosend take seal write", "keys"),
    ("go-reports", WRITE, "A product in Go or Rust reports a use",
     "A product in Go or Rust sends a message to a queue. audit-writer takes it, audit-seal seals it, and the writer writes both logs.",
     "go queue writer seal kms bucket", "go gosend take seal write", "keys"),
    ("other-product-reports", WRITE, "Any other product reports a use",
     "A product reports to audit-receiver, which is planned. The receiver puts the message in the queue and audit-writer writes it.",
     "prod recv queue writer seal kms bucket", "prod report send take write", "seal keys"),
    ("sign-in", WRITE, "Someone signs in",
     "A product asks audit-seal for a pseudonym, sends the record through the queue, and audit-writer writes it to the audit log.",
     "go queue writer seal kms bucket", "go gohide gosend take write", "seal keys"),
    ("same-twice", WRITE, "The same message comes twice",
     "A product sends a use again with the same id, and audit-writer keeps it once.",
     "prod recv queue writer bucket", "report send writer bucket", "take write"),
    ("wrong-message", WRITE, "A message is wrong",
     "audit-writer takes a faulty message from the queue and puts it into quarantine in the bucket.",
     "queue writer seal bucket", "take write queue bucket", "seal"),
    ("late-use", WRITE, "A use is reported late",
     "A product sends a use that it kept in its database, or a person repairs one that is too old.",
     "go bill queue writer bucket", "go gosend writer bill bucket", "take write"),
    ("receiver-down", WRITE, "audit-receiver is down",
     "A product cannot reach the receiver. It either keeps the use in its database or refuses the action.",
     "prod recv", "prod report", ""),
    ("writer-or-queue-down", WRITE, "The writer or the queue is down",
     "The queue keeps messages while audit-writer is down. When the queue is down, products cannot send.",
     "go prod recv queue writer", "queue take gosend prod", ""),
    ("make-the-bill", READ, "Make the bill",
     "Billing asks the reader for totals. The reader reads the usage log and has audit-seal open the records.",
     "bill reader bucket seal kms", "bread fetch open reader bill", "keys"),
    ("auditor-searches", READ, "An auditor searches",
     "An indexer fills a search index from the log. The auditor asks the reader, which searches the index and opens the record.",
     "person reader index indexer bucket seal kms", "toix fill aread find fetch open", "keys"),
    ("prove-the-log", READ, "Prove that the log is honest",
     "audit verify reads the log in the bucket and checks its signed points.",
     "bucket verify", "check bucket verify", ""),
    ("customer-leaves", READ, "A customer leaves",
     "A reviewed list tells audit-seal to refuse the customer's keys. The log in the bucket stays whole.",
     "seal writer bucket", "seal seal bucket", "write"),
]


def esc(s):
    return html.escape(s, quote=True)


def text(x, y, s, cls=""):
    return f'<text x="{x}" y="{y}" class="{cls}">{esc(s)}</text>' if s else ""


def draw_box(b, dim):
    x, y, w, h, fill = b["x"], b["y"], b["w"], b["h"], b["fill"]
    cls = "box" + (" dash" if b["dashed"] else "")
    on = "on" if fill else ""
    out = [f'<g class="{"dim" if dim else "lit"}">', f'<rect class="{cls}" x="{x}" y="{y}" width="{w}" height="{h}"/>']
    if fill:
        out.append(f'<rect class="{fill}" x="{x + 2}" y="{y + 2}" width="{w - 4}" height="{h - 4}"/>')
    out.append(text(x + 12, y + 27, b["title"], ("h " + on).strip()))
    ry = y + 36
    for row in b["rows"]:
        if isinstance(row, tuple):
            colour, label = row
            out.append(f'<rect class="{colour}" x="{x + 10}" y="{ry}" width="{w - 20}" height="26"/>')
            out.append(text(x + 17, ry + 18, label, "l on"))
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
    out = [f'<g class="{"hot" if hot else "dim"}">', f'<path class="e" d="{a["d"]}"/>', head(pts[-1], pts[-2])]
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
        body.append(draw_arrow(a, name in hot))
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
    OUT.mkdir(parents=True, exist_ok=True)
    for slug, layout, title, desc, lit, places, more in CASES:
        (OUT / f"{slug}.svg").write_text(picture(layout, title, desc, lit, places, more), encoding="utf-8", newline="\n")


if __name__ == "__main__":
    main()
