import { describe, expect, test } from "bun:test";
import { Progress } from "../static/js/progress.js";

const wait = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

function progressHarness() {
    let text = "";
    let reveals = 0;
    const el = {
        set textContent(v) {
            text = v;
        },
        get textContent() {
            return text;
        },
        scrollIntoView() {
            reveals++;
        },
    };
    globalThis.performance = { now: () => Date.now() };
    return {
        el,
        progress: new Progress(el),
        text: () => text,
        reveals: () => reveals,
    };
}

describe("Progress", () => {
    test("phase label, bar, and byte counts use separate narrow-screen lines", () => {
        const { progress, text } = progressHarness();
        progress.done("download", 1024);
        expect(text().split("\n")).toEqual([
            "download 100% done",
            "[####################]",
            "1.0 KiB / 1.0 KiB",
        ]);
    });

    test("pulse renders the first working state immediately", () => {
        const { progress, text, reveals } = progressHarness();
        const stop = progress.pulse("decrypt", 1024, "working");
        try {
            expect(text()).toMatch(/decrypt.*0%.*working/);
            expect(reveals()).toBe(1);
        } finally {
            stop();
        }
    });

    test("new phase reveals a previously hidden progress output", () => {
        const { el, progress } = progressHarness();
        el.hidden = true;
        progress.set("download", 0, 1024, "fetching");
        expect(el.hidden).toBe(false);
    });

    test("first phase update renders immediately", () => {
        const { progress, text, reveals } = progressHarness();

        progress.set("upload", 0, 1024, "sending");

        expect(text()).toMatch(/upload.*0%.*sending/);
        expect(reveals()).toBe(1);
    });

    test("the current phase replaces previous phases and ignores stale updates", async () => {
        const { progress, text } = progressHarness();
        const stop = progress.pulse("zip", 100, "working");
        try {
            progress.set("zip", 50, 100, "working");
            progress.set("upload", 0, 100, "sending");
            await wait(700);
            expect(text()).toMatch(/^upload.*0%.*sending/);
            expect(text()).not.toContain("zip");
            progress.done("zip", 100);
            progress.done("upload", 100);
            expect(text()).toMatch(/^upload.*100%.*done/);
            expect(text().split("\n")).toHaveLength(3);
        } finally {
            stop();
        }
    });

    test("reset clears failed phase before retry success", async () => {
        const { progress, text } = progressHarness();
        progress.pulse("decrypt", 100, "working");
        progress.fail("decrypt", "wrong password");
        expect(text()).toContain("failed: wrong password");

        progress.reset();
        expect(text()).toBe("");
        progress.pulse("decrypt", 100, "working");
        progress.done("decrypt", 100);
        await wait(700);
        expect(text()).toMatch(/decrypt.*100%.*done/);
        expect(text()).not.toContain("failed");
    });

    test("immediate done is not overwritten by pending pulse", async () => {
        const { progress, text } = progressHarness();
        progress.pulse("unzip", 1000, "working");
        progress.done("unzip", 1000);
        await wait(700);
        expect(text()).toMatch(/unzip.*100%.*done/);
        expect(text()).not.toContain("working");
    });

    test("reset clears active pulse timers", async () => {
        const { progress, text } = progressHarness();
        progress.pulse("download", 500, "working");
        progress.reset();
        await wait(1200);
        expect(text()).toBe("");
    });

    test("state relabels a pulse then reverts before done (fallback flow)", async () => {
        const { progress, text } = progressHarness();
        const stop = progress.pulse("decrypt", 100, "working");
        // fallback decided: relabel to indicate the pure-JS file fetch
        progress.state("decrypt", "loading pure JS");
        expect(text()).toContain("loading pure JS");
        // a later pulse tick must keep the relabeled state, not revert on its own
        await wait(1200);
        expect(text()).toContain("loading pure JS");
        // fetch complete: revert to the same label the native decrypt path uses
        progress.state("decrypt", "working");
        await wait(1200);
        expect(text()).toContain("working");
        expect(text()).not.toContain("pure JS");
        stop();
        progress.done("decrypt", 100);
        await wait(700);
        expect(text()).toMatch(/decrypt.*100%.*done/);
        expect(text()).not.toContain("pure JS");
    });
});
