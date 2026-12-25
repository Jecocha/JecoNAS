#!/usr/bin/env python3
"""Genera CHANGELOG.md y sincroniza el historial desplegable en README.md desde panel/web/changelog.json."""
import json
import re
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
SRC = ROOT / "panel/web/changelog.json"
DST_REPO = ROOT / "CHANGELOG.md"
DST_WIN = Path("/mnt/j/Google Antigravity/JecoNAS OS/CHANGELOG.md")
README = ROOT / "README.md"

START_MARK = "<!-- CHANGELOG:START -->"
END_MARK = "<!-- CHANGELOG:END -->"

TYPE_LABELS = {
    "major": "MAJOR (X.0.0 — Cambio mayor)",
    "minor": "MINOR (x.Y.0 — Nuevas funciones)",
    "patch": "PATCH (x.y.Z — Correcciones / Seguridad)",
}

def fmt_plats(plats):
    m = {"rn104": "RN104 (armhf)", "amd64": "PC x86-64 (amd64)"}
    return ", ".join(m.get(p, p) for p in (plats or ["rn104"]))

def fmt_plats_short(plats):
    m = {"rn104": "RN104", "amd64": "x86-64"}
    return " · ".join(m.get(p, p) for p in (plats or ["rn104"]))

def render_release_block(r):
    t = r["type"].upper()
    plats = fmt_plats_short(r.get("platforms"))
    out = [f"### v{r['version']} — {r['title']} (`{t}` · {plats} · {r['date']})", ""]
    for c in r["changes"]:
        out.append(f"- {c}")
    out.append("")
    return "\n".join(out)

def build_readme_section(rels):
    lines = [
        START_MARK,
        "## Historial de cambios (Changelog — SemVer X.Y.Z)",
        "",
        "Esquema `MAJOR.MINOR.PATCH`: **MAJOR** cambios mayores de plataforma/SO · **MINOR** nuevas funciones compatibles · **PATCH** correcciones de bugs y seguridad.",
        "",
    ]
    if rels:
        lines.append(render_release_block(rels[0]).rstrip())
        if len(rels) > 1:
            lines.extend([
                "",
                "<details>",
                f"<summary><strong>Ver versiones anteriores ({len(rels) - 1})</strong></summary>",
                "",
            ])
            for r in rels[1:]:
                lines.append(render_release_block(r))
            lines.extend([
                "</details>",
            ])
    lines.append("")
    lines.append(END_MARK)
    return "\n".join(lines)

def main():
    data = json.loads(SRC.read_text(encoding="utf-8"))
    pol = data["semverPolicy"]
    rels = data["releases"]

    lines = [
        "# Changelog de JecoNAS (RN104 + x86-64)",
        "",
        f"Política de versionado oficial: **{pol['scheme']}**",
        f"- **MAJOR (`X.0.0`):** {pol['major']}",
        f"- **MINOR (`x.Y.0`):** {pol['minor']}",
        f"- **PATCH (`x.y.Z`):** {pol['patch']}",
        "- **Plataformas:** Misma versión SemVer limpia (`X.Y.Z`, con metadato SemVer 2.0 `+armhf` / `+amd64` en formato texto único) diferenciando plataforma en etiquetas (`RN104` / `x86-64`) y nombre del artefacto (`-arm.img`, `-amd64.iso`, `-amd64.jup`).",
        "",
        f"> **Nota de alineación SemVer:** {data['migrationNote']}",
        "",
        "## Resumen de versiones",
        "",
        "| Versión | Tipo SemVer | Plataformas | Fecha | Título |",
        "| :--- | :--- | :--- | :--- | :--- |",
    ]
    for r in rels:
        t = r["type"].upper()
        plats = fmt_plats(r.get("platforms"))
        lines.append(f"| **{r['version']}** | `{t}` | {plats} | {r['date']} | {r['title']} |")

    lines.append("")
    for r in rels:
        eq_note = f" · *(antes `{r['legacyVersion']}`, cabecera .img `{r.get('firmwareHeader','')}`)*" if r.get("legacyVersion") and r["legacyVersion"] != r["version"] else ""
        t_lbl = TYPE_LABELS.get(r["type"], r["type"].upper())
        plats = fmt_plats(r.get("platforms"))
        lines.append(f"## v{r['version']} — {r['title']} ({r['date']})")
        lines.append(f"- **Tipo:** {t_lbl} · **Plataformas:** {plats}{eq_note}")
        for c in r["changes"]:
            lines.append(f"- {c}")
        lines.append("")

    content = "\n".join(lines).rstrip() + "\n"
    DST_REPO.write_text(content, encoding="utf-8")
    print(f"Generado {DST_REPO} ({len(rels)} versiones)")
    if DST_WIN.parent.exists():
        DST_WIN.write_text(content, encoding="utf-8")
        print(f"Generado {DST_WIN} ({len(rels)} versiones)")

    if README.exists():
        rd = README.read_text(encoding="utf-8")
        if START_MARK in rd and END_MARK in rd:
            block = build_readme_section(rels)
            pattern = re.escape(START_MARK) + r".*?" + re.escape(END_MARK)
            new_rd = re.sub(pattern, lambda _: block, rd, count=1, flags=re.S)
            README.write_text(new_rd, encoding="utf-8")
            print(f"Actualizado bloque desplegable en {README} ({len(rels)} versiones)")
        else:
            print(f"AVISO: no se encontraron marcadores {START_MARK} / {END_MARK} en {README}")

if __name__ == "__main__":
    main()
