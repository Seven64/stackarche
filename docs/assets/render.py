# Zeichnet Logo, Banner und Schaubilder als SVG. Schrift wird in Umrisse umgewandelt, deshalb braucht niemand
# die Schriftart.
# Aufruf: python docs/assets/render.py ORDNER_MIT_OPEN_SANS
"""Draws logo, banner and diagrams. Text becomes outlines, so the files need no font.

    python docs/assets/render.py FONT_FOLDER

FONT_FOLDER holds Open Sans (SIL Open Font License) as published in the npm
package @fontsource/open-sans, folder "files". Needs fonttools and brotli.
The PNG files are made by docs/assets/render-png.mjs.
"""
# Benutzte Pakete. fontTools liest Schriftdateien.
import sys
from pathlib import Path

from fontTools.misc.transform import Transform
from fontTools.pens.svgPathPen import SVGPathPen
from fontTools.pens.transformPen import TransformPen
from fontTools.ttLib import TTFont

# Zielordner, die beiden Grundfarben und ein Speicher für geladene Schriften.
HERE = Path(__file__).parent
BLACK, WHITE = "#0A0A0A", "#FFFFFF"
FONTS = {}


# Lädt eine Schriftstärke und merkt sie sich.
def font(weight):
    if weight not in FONTS:
        f = TTFont(Path(sys.argv[1]) / f"open-sans-latin-{weight}-normal.woff2")
        FONTS[weight] = (f, f.getGlyphSet(), f.getBestCmap())
    return FONTS[weight]


# Wandelt einen Text in Umrisse um. anchor bestimmt, ob x links, in der Mitte oder rechts liegt.
def text(s, x, y, size, color, weight=400, anchor="start", tracking=0.0):
    f, glyphs, cmap = font(weight)
    # Umrechnung von Schrifteinheiten in Bildpunkte.
    scale = size / f["head"].unitsPerEm
    # Buchstaben nachschlagen und die Breite berechnen.
    names = [cmap[ord(c)] for c in s]
    step = tracking * size
    width = sum(glyphs[n].width * scale + step for n in names) - step
    # Startpunkt je nach Ausrichtung verschieben.
    x -= {"start": 0, "middle": width / 2, "end": width}[anchor]
    # Zahlen kurz schreiben, damit die Dateien klein bleiben.
    pen = SVGPathPen(glyphs, ntos=lambda v: f"{v:.2f}".rstrip("0").rstrip("."))
    # Jeden Buchstaben zeichnen. -scale dreht ihn um, weil bei Schriften oben positiv ist.
    for n in names:
        glyphs[n].draw(TransformPen(pen, Transform(scale, 0, 0, -scale, x, y)))
        x += glyphs[n].width * scale + step
    return f'<path fill="{color}" d="{pen.getCommands()}"/>\n'


# Das Zeichen: gestapelte Container im Schiffsrumpf, auf einem Raster von 64 × 64.
def mark(color, x=0.0, y=0.0, scale=1.0):
    """A stack of containers, kept safe in the hull of an ark. 64 × 64 grid."""
    return (f'<g transform="translate({x} {y}) scale({scale})">'
            f'<path fill="none" stroke="{color}" stroke-width="6" d="M10 26v8a22 22 0 0 0 44 0v-8"/>'
            f'<path fill="{color}" d="M21 6h22v9H21zM21 19h22v9H21zM21 32h22v9H21z"/></g>\n')


# Schreibt eine SVG-Datei mit Titel für Vorleseprogramme.
def save(name, width, height, title, body, box=None):
    box = box or f"0 0 {width} {height}"
    (HERE / f"{name}.svg").write_text(
        f'<svg xmlns="http://www.w3.org/2000/svg" width="{width}" height="{height}" viewBox="{box}" role="img" aria-label="{title}">\n'
        f"<title>{title}</title>\n{body}</svg>\n", encoding="utf-8", newline="\n")


# Zeichen, Schriftzug und Profilbild in Schwarz und Weiß.
def brand():
    for name, color in (("black", BLACK), ("white", WHITE)):
        save(f"mark-{name}", 512, 512, "StackArche", mark(color), "0 0 64 64")
        save(f"logo-{name}", 1312, 224, "StackArche",
             mark(color, -7, -4) + text("StackArche", 60, 43, 46, color, 700, tracking=0.004), "0 0 328 56")
    save("avatar", 512, 512, "StackArche", f'<path fill="{BLACK}" d="M0 0h512v512H0z"/>\n' + mark(WHITE, 112, 106, 4.5))


# Banner für die Startseite des Repositorys.
def banner():
    # Vier Schritte am unteren Rand.
    steps = [("Auswählen", "Projekt oder Teile"), ("Sichern", "verschlüsselt, nur Änderungen"),
             ("Kopieren", "auf ein zweites Ziel"), ("Zurückholen", "auch ohne StackArche")]
    # Hintergrund, Name, Beschreibung, Zeichen und Linie.
    b = f'<path fill="{BLACK}" d="M0 0h1280v640H0z"/>\n'
    b += text("StackArche", 76, 250, 128, WHITE, 700, tracking=-0.015)
    b += text("Docker-Backup mit Weboberfläche", 80, 334, 35, WHITE)
    b += text("für die QNAP im eigenen Haus", 80, 382, 35, WHITE)
    b += mark(WHITE, 868, 82, 5.6)
    b += f'<path fill="none" stroke="#8A8A86" d="M80 492.500h1120"/>\n'
    # Die vier Schritte gleichmäßig verteilen.
    for i, (head, sub) in enumerate(steps):
        x = 80 + i * 290
        b += f'<path fill="{WHITE}" d="M{x} 488h9v9h-9z"/>\n'
        b += text(head, x, 538, 25, WHITE, 700) + text(sub, x, 570, 18, "#A8A8A4")
    save("banner", 1280, 640, "StackArche: Docker-Backup mit Weboberfläche", b)


# Hilfsklasse für Schaubilder in heller oder dunkler Ausführung.
class Diagram:
    # Farben wählen und mit leerem Bild beginnen.
    def __init__(self, dark):
        self.ink, self.soft, self.line = ("#FFFFFF", "#A8A8A4", "#7A7A7A") if dark else (BLACK, "#5A5A57", "#8A8A86")
        self.body = ""

    # Kasten mit Überschrift und Untertitel. strong füllt ihn aus.
    def box(self, x, y, w, h, head, sub, strong=False):
        fill = self.ink if strong else "none"
        ink, soft = (("#0A0A0A", "#3A3A38") if self.ink == "#FFFFFF" else ("#FFFFFF", "#D5D5D2")) if strong else (self.ink, self.soft)
        self.body += f'<rect x="{x + .5}" y="{y + .5}" width="{w - 1}" height="{h - 1}" rx="6" fill="{fill}" stroke="{self.ink if strong else self.line}"/>\n'
        self.body += text(head, x + w / 2, y + h / 2 - 5, 16, ink, 600, "middle") + text(sub, x + w / 2, y + h / 2 + 17, 13, soft, 400, "middle")

    # Pfeil entlang mehrerer Punkte, auf Wunsch beschriftet.
    def arrow(self, points, label="", at=None):
        path = "M" + "L".join(f"{x} {y}" for x, y in points)
        # Richtung des letzten Stücks bestimmen und die Pfeilspitze zeichnen.
        (x0, y0), (x1, y1) = points[-2:]
        dx, dy = (x1 > x0) - (x1 < x0), (y1 > y0) - (y1 < y0)
        head = f"M{x1 - 7 * dx - 4 * dy} {y1 - 7 * dy - 4 * dx}L{x1} {y1}L{x1 - 7 * dx + 4 * dy} {y1 - 7 * dy + 4 * dx}"
        self.body += f'<path fill="none" stroke="{self.line}" stroke-width="1.500" d="{path}{head}"/>\n'
        if label:
            self.body += text(label, *at, 13, self.soft, 400, "middle")


# Beschriftungen auf Deutsch und Englisch.
TEXTS = {
    "": dict(
        arch="Aufbau von StackArche", flow="Ablauf eines Backups",
        browser=("Browser", "PC, Tablet oder Handy"), app=("StackArche", "Oberfläche und Zeitplan"), docker=("Docker", "auf der NAS"),
        projects=("Projekte", "Volumes, Ordner, Images"), helper=("Hilfscontainer", "restic und rclone"), targets=("Backup-Ziele", "USB, NAS, SMB, WebDAV, SFTP"),
        labels=("HTTP oder HTTPS", "Docker-Socket", "startet je Vorgang", "nur lesend", "verschlüsselt"),
        steps=[("Prüfen", "Ziele erreichbar?"), ("Vorbereiten", "Images, SQL-Export"), ("Anhalten", "nur dieses Projekt"),
               ("Lesen", "nur Änderungen"), ("Starten", "auch nach Fehlern"), ("Abschließen", "Kopien, Aufräumen")],
        halt="Nur in dieser Zeit steht das Projekt still"),
    "-en": dict(
        arch="How StackArche is built", flow="Course of a backup",
        browser=("Browser", "PC, tablet or phone"), app=("StackArche", "interface and schedule"), docker=("Docker", "on the NAS"),
        projects=("Projects", "volumes, folders, images"), helper=("Helper container", "restic and rclone"), targets=("Backup targets", "USB, NAS, SMB, WebDAV, SFTP"),
        labels=("HTTP or HTTPS", "Docker socket", "started per task", "read-only", "encrypted"),
        steps=[("Check", "targets reachable?"), ("Prepare", "images, SQL export"), ("Halt", "this project only"),
               ("Read", "changes only"), ("Start", "even after errors"), ("Finish", "copies, clean-up")],
        halt="The project only stands still during this time"),
}


# Beide Schaubilder in jeder Sprache, hell und dunkel.
def diagrams():
    for lang, t in TEXTS.items():
        for mode in ("light", "dark"):
            d = Diagram(mode == "dark")
            l = t["labels"]
            # Aufbau: sechs Kästen, dann die Pfeile dazwischen.
            d.box(0, 0, 220, 68, *t["browser"])
            d.box(370, 0, 220, 68, *t["app"], strong=True)
            d.box(740, 0, 220, 68, *t["docker"])
            d.box(0, 190, 220, 68, *t["projects"])
            d.box(370, 190, 220, 68, *t["helper"])
            d.box(740, 190, 220, 68, *t["targets"])
            # Pfeile zwischen den Kästen mit Beschriftung.
            d.arrow([(228, 34), (362, 34)], l[0], (295, 25))
            d.arrow([(598, 34), (732, 34)], l[1], (665, 25))
            d.arrow([(850, 76), (850, 129), (480, 129), (480, 182)], l[2], (665, 120))
            d.arrow([(228, 224), (362, 224)], l[3], (295, 215))
            d.arrow([(598, 224), (732, 224)], l[4], (665, 215))
            save(f"aufbau{lang}-{mode}", 960, 258, t["arch"], d.body)

            # Ablauf: sechs Schritte nebeneinander, die Phase des Stillstands ist gefüllt.
            d = Diagram(mode == "dark")
            for i, s in enumerate(t["steps"]):
                x = i * 164
                d.box(x, 0, 140, 68, *s, strong=i in (2, 3, 4))
                if i:
                    d.arrow([(x - 22, 34), (x - 3, 34)])
            # Klammer unter den Schritten, in denen das Projekt steht.
            d.body += f'<path fill="none" stroke="{d.line}" stroke-width="1.500" d="M328 80v10H796v-10"/>\n'
            d.body += text(t["halt"], 562, 112, 13, d.soft, 400, "middle")
            save(f"ablauf{lang}-{mode}", 960, 120, t["flow"], d.body)


# Alles zeichnen.
brand()
banner()
diagrams()
