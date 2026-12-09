import { describe, expect, test } from "bun:test";
import { Progress } from "../static/js/progress.js";

const wait = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

function progressHarness(
    journey = false,
    plans = ["zip,upload", "zip,encrypt,upload"],
) {
    let text = "";
    let reveals = 0;
    const status = { textContent: "" };
    const routes = plans.map((phases) => {
        const car = {
            setAttribute(name, value) {
                this[name] = value;
            },
        };
        return {
            dataset: { progressRoute: phases },
            car,
            querySelectorAll: () => [car],
        };
    });
    const el = {
        dataset: {},
        querySelector: () => (journey ? status : null),
        querySelectorAll: () => (journey ? routes : []),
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
        text: () => (journey ? status.textContent : text),
        routes,
        reveals: () => reveals,
    };
}

describe("Progress", () => {
    test("download journeys include decryption only when selected and finish after extraction", () => {
        for (const phases of [
            ["download", "unzip"],
            ["download", "decrypt", "unzip"],
        ]) {
            const { el, progress, text, routes } = progressHarness(true, [
                "download,unzip",
                "download,decrypt,unzip",
            ]);
            progress.plan(phases);
            const route = routes.find((item) => !item.hidden);
            progress.set("download", 50, 100, "fetching");
            expect(
                Number.parseFloat(
                    route.car.transform.slice("translate(".length),
                ),
            ).toBeCloseTo(32 + (296 * 0.5) / (phases.length + 1));
            progress.done("download", 100);
            expect(el.dataset.journeyState).toBe("moving");
            if (phases.includes("decrypt")) progress.done("decrypt", 100);
            const stop = progress.pulse("unzip", 100, "working");
            expect(text()).toBe("unzip working\n100 B");
            expect(el.dataset.journeyState).toBe("moving");
            stop();
            progress.done("unzip", 100);
            expect(route.car.transform).toBe("translate(328 65)");
            expect(el.dataset.journeyState).toBe("done");
            expect(text()).toBe("unzip 100% done\n100 B / 100 B");
            progress.reset();
            expect(routes[0].hidden).toBe(false);
            expect(routes[0].car.transform).toBe("translate(32 65)");
        }
    });

    test("village road follows selected phases and waits for confirmation at the flag", async () => {
        const { el, progress, text, routes } = progressHarness(true);
        progress.plan(["zip", "encrypt", "upload"]);
        expect(routes[0].hidden).toBe(true);
        expect(routes[1].hidden).toBe(false);
        const car = routes[1].car;
        const stop = progress.pulse("zip", 1024, "working");
        try {
            await wait(700);
            expect(car.transform).toBe("translate(32 65)");
            expect(text()).toBe("zip working\n1.0 KiB");
            expect(el.dataset.journeyState).toBe("moving");
        } finally {
            stop();
        }
        progress.done("zip", 1024);
        expect(car.transform).toBe(`translate(${32 + 296 / 4} 65)`);
        progress.done("encrypt", 1024);
        progress.set("upload", 512, 1024, "sending");
        expect(car.transform).toBe(`translate(${32 + (296 * 2.5) / 4} 65)`);
        progress.set("upload", 1024, 1024, "working");
        progress.flush();
        expect(car.transform).toBe(`translate(${32 + (296 * 3) / 4} 65)`);
        expect(el.dataset.journeyState).toBe("moving");
        progress.done("upload", 1024);
        expect(car.transform).toBe("translate(328 65)");
        expect(el.dataset.journeyState).toBe("done");
        expect(text()).not.toContain("[###");
    });

    test("village road freezes on failure and resets the same artwork for a retry", async () => {
        const { el, progress, text, routes } = progressHarness(true);
        const car = routes[0].car;
        progress.set("upload", 50, 100, "sending");
        const position = car.transform;
        progress.set("upload", 90, 100, "sending");
        progress.fail("upload", "network error");
        progress.done("upload", 100);
        await wait(700);
        expect(car.transform).toBe(position);
        expect(el.dataset.journeyState).toBe("failed");
        expect(text()).toBe("upload failed: network error");
        progress.reset();
        expect(el.hidden).toBe(true);
        expect(el.dataset.journeyState).toBe("idle");
        expect(text()).toBe("");
        expect(routes[0].car).toBe(car);
        expect(car.transform).toBe("translate(32 65)");
        progress.set("upload", 0, 100, "sending");
        progress.done("upload", 100);
        expect(el.dataset.journeyState).toBe("done");
        expect(text()).toBe("upload 100% done\n100 B / 100 B");
    });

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
