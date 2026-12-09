// Save the finished village art for server rendering on the first visit.
import { readFileSync, writeFileSync } from "node:fs";
import "./static/js/draw/hangul.js";
import "./static/js/draw/draw.js";
import "./static/js/draw/art.js";

const {
    C,
    cr,
    shape,
    svg,
    ell,
    line,
    poly,
    letter,
    measure,
    rrect,
    tomb,
    pill,
    paper,
    face,
    art,
} = globalThis.BM;
const at = (x, y, s, body) =>
    `<g transform="translate(${x} ${y}) scale(${s})">${body}</g>`;
const text = (label, x, y, size, color, outline, anchor = "start") =>
    letter(label, { x, y, size, color, outline, anchor });
const fit = (label, width, max) =>
    Math.min(max, (max * width) / Math.max(1, measure(label, max)));
const sections = {
    archive: [C.blue, C.sun, () => at(70, 40, 1, cr.pig("tp"))],
    upload: [C.red, "#FFF", () => at(70, 44, 1, cr.car(C.sun, "tc", 26))],
    api: [C.orange, "#FFF", () => at(70, 38, 1, cr.octopus("to"))],
    admin: [C.pink, C.sun, () => at(70, 42, 1, cr.oldman("ta"))],
    error: [C.grass, C.sun, () => at(70, 40, 1, cr.ghost("#FFF", "te"))],
};

function tab(section, label, active) {
    const [color, ink, icon] = sections[section];
    const size = fit(label, 118, 26);
    return svg(
        140,
        120,
        shape(tomb(4, 6, 132, 200), {
            fill: active ? color : C.off,
            sw: 5,
            seed: `tab${section}`,
        }) +
            icon() +
            text(
                label,
                70,
                98 - size,
                size,
                active ? ink : "#000",
                active ? "#000" : null,
                "middle",
            ),
        "tab",
    );
}

function logo(name) {
    return svg(
        260,
        110,
        shape(ell(130, 56, 122, 46), {
            fill: C.red,
            stroke: null,
            amp: 7,
            seed: "logo",
        }) +
            text("Share://", 130, 18, 50, C.sun, "#000", "middle") +
            text(name, 214, 70, 22, "#FFF", "#000", "middle"),
        "logo",
    );
}

function sun() {
    let rays = "";
    for (let i = 0; i < 10; i++) {
        const a = (i * Math.PI) / 5;
        const point = (r) => [56 + Math.cos(a) * r, 46 + Math.sin(a) * r];
        rays += line([point(36), point(48)], {
            sw: 5,
            stroke: C.red,
            seed: `ray${i}`,
        });
    }
    return svg(
        112,
        92,
        rays +
            shape(ell(56, 46, 30, 28), { fill: C.sun, sw: 5, seed: "sun" }) +
            face(56, 46, 26, "sunf", "open"),
        "scene",
    );
}

function ground({ name, footer }) {
    return svg(
        950,
        210,
        poly(
            [
                [0, 210],
                [0, 70],
                [120, 52],
                [260, 66],
                [430, 46],
                [600, 62],
                [760, 44],
                [950, 58],
                [950, 210],
            ],
            {
                fill: C.ground,
                sw: 6,
                seed: "ground",
                amp: 3,
            },
        ) +
            text(name, 30, 78, fit(name, 260, 62), "#000") +
            at(380, 128, 1.1, cr.car(C.red, "gc", 24)) +
            at(470, 120, 1.3, cr.villager(C.blue, "gv")) +
            at(560, 128, 1.2, cr.turtle("gt")) +
            at(680, 118, 1.3, cr.pig("gp")) +
            at(800, 124, 1.2, cr.octopus("go")) +
            at(880, 110, 1, cr.flower("gf")) +
            text(footer, 30, 166, 18, "#000"),
        "ground",
    );
}

function heading(section, label, remark) {
    const [color, ink, icon] = sections[section];
    const width = Math.ceil(measure(label, 40)) + 150;
    const bubble = remark ? Math.ceil(measure(remark, 16)) + 40 : 0;
    return svg(
        width + bubble,
        96,
        shape(pill(4, 8, width - 8, 80), {
            fill: color,
            sw: 6,
            seed: `h${label}`,
        }) +
            at(-6, 8, 1, icon()) +
            text(label, 120, 28, 40, ink, "#000") +
            (remark
                ? shape(ell(width + bubble / 2 - 4, 46, bubble / 2 - 4, 30), {
                      fill: "#FFF",
                      sw: 4,
                      seed: `r${remark}`,
                  }) +
                  poly(
                      [
                          [width + 6, 52],
                          [width - 8, 64],
                          [width + 14, 60],
                      ],
                      {
                          fill: "#FFF",
                          stroke: null,
                          seed: "rt",
                      },
                  ) +
                  text(
                      remark,
                      width + bubble / 2 - 4,
                      38,
                      16,
                      "#000",
                      null,
                      "middle",
                  )
                : ""),
        "title",
    );
}

function transferJourney(phases, catalog) {
    const start = 32;
    const end = 328;
    const roadY = 90;
    let road = "";
    for (let i = 0; i <= phases.length; i++) {
        const from = start + ((end - start) * i) / (phases.length + 1);
        const to = start + ((end - start) * (i + 1)) / (phases.length + 1);
        road += line(
            [
                [from + 6, roadY],
                [to - 6, roadY],
            ],
            {
                sw: 2.5,
                amp: 2.2,
                seed: `journey-road-${i}`,
                extra: ' stroke-dasharray="7 7"',
            },
        );
    }
    for (let i = 0; i < phases.length + 2; i++) {
        const x = start + ((end - start) * i) / (phases.length + 1);
        road += shape(ell(x, roadY, 6, 6), {
            fill: C.sun,
            sw: 3,
            amp: 1,
            seed: `journey-dot-${i}`,
        });
        if (i > 0 && i <= phases.length) {
            const label = catalog.phase[phases[i - 1]];
            road += text(
                label,
                x,
                111 + (phases.length > 2 && i === 2 ? 24 : 0),
                fit(label, 68, 20),
                "#000",
                null,
                "middle",
            );
        }
    }
    road +=
        line(
            [
                [end, roadY - 8],
                [end, 24],
            ],
            {
                sw: 3,
                seed: "journey-flagpole",
            },
        ) +
        poly(
            [
                [end, 24],
                [end + 24, 35],
                [end, 47],
            ],
            {
                fill: C.sun,
                sw: 3,
                seed: "journey-flag",
            },
        );
    road += `<g class="journey-car" data-progress-car transform="translate(${start} 65)"><g class="journey-car-shake"><g transform="scale(-1 1)">${cr.car(C.sun, "journey-car", 24)}</g></g></g>`;
    return svg(360, phases.length > 2 ? 168 : 144, road, "journey-road");
}

const headings = {
    "share.sharesTitle": "archive",
    "upload.title": "upload",
    "api.usageTitle": "api",
    "admin.loginTitle": "admin",
    "admin.title": "admin",
    "admin.sharesTitle": "admin",
    "admin.actionsTitle": "admin",
    404: "error",
};
const saved = {
    sun: sun(),
    cloud: art.scene("cloud1"),
    bird: art.scene("bird1"),
    garbage: art.scene("garbage"),
    "api-extinct": svg(240, 180, at(120, 92, 3.5, cr.octopus("extinct", true))),
};
for (const lang of ["en", "ko"]) {
    const catalog = JSON.parse(
        readFileSync(
            new URL(`./static/i18n/${lang}.json`, import.meta.url),
            "utf8",
        ),
    );
    const localized = {
        logo: logo(catalog.village.name),
        ground: ground(catalog.village),
        "upload-journey": transferJourney(["zip", "upload"], catalog),
        "upload-journey-encrypted": transferJourney(
            ["zip", "encrypt", "upload"],
            catalog,
        ),
        "download-journey": transferJourney(["download", "unzip"], catalog),
        "download-journey-encrypted": transferJourney(
            ["download", "decrypt", "unzip"],
            catalog,
        ),
    };
    for (const section of ["archive", "upload", "api", "admin"]) {
        localized[`${section}-off`] = tab(section, catalog.nav[section], false);
        localized[`${section}-on`] = tab(section, catalog.nav[section], true);
    }
    for (const [key, section] of Object.entries(headings)) {
        const label =
            key === "404"
                ? key
                : key.split(".").reduce((node, part) => node[part], catalog);
        localized[key] = heading(
            section,
            label,
            key === "admin.actionsTitle" ? "" : catalog.remark[section],
        );
    }
    for (const [key, image] of Object.entries(localized)) {
        saved[key] =
            (saved[key] || "") +
            image.replace("<svg ", `<svg data-lang="${lang}" `);
    }
}

const svgURL = (markup) =>
    `url("data:image/svg+xml,${encodeURIComponent(markup.replace("<svg ", '<svg xmlns="http://www.w3.org/2000/svg" '))}")`;
const frame = (radius, fill) =>
    svgURL(
        svg(
            96,
            64,
            shape(rrect(4, 4, 88, 56, radius), {
                fill,
                sw: 5,
                seed: "frame",
                amp: 1.5,
            }),
        ),
    );
const css = `/* Generated by bun web/generate-village.mjs. */
:root {
    --paper-art: ${svgURL(svg(950, 116, paper(950, 116)))};
    --panel-art: ${frame(18, "#FFF")};
    --notice-art: ${frame(18, "#FFF7B0")};
    --error-art: ${frame(18, C.sun)};
    --button-art: ${frame(28, C.sky)};
    --language-art: ${frame(28, C.pink)};
    --hover-art: ${frame(28, C.green)};
    --disabled-art: ${frame(28, C.off)};
    --row-art: ${frame(12, C.sky)};
    --row-hover-art: ${frame(12, C.green)};
}
`;
writeFileSync(new URL("./static/css/village-art.css", import.meta.url), css);
writeFileSync(
    new URL("./templates/village-art.json", import.meta.url),
    `${JSON.stringify(saved, null, 2)}\n`,
);
