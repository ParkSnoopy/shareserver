import { afterEach, expect, test } from "bun:test";
import {
    recoverChallenge,
    resetChallengeRecovery,
} from "../../container/anubis/recovery.mjs";

const originals = new Map();
afterEach(() => {
    for (const [name, descriptor] of originals) {
        if (descriptor) Object.defineProperty(globalThis, name, descriptor);
        else delete globalThis[name];
    }
    originals.clear();
});

function harness({ online = true, attempts = 0, storage = true } = {}) {
    const values = new Map([["shareserver:anubis-retries", String(attempts)]]);
    const timers = new Map();
    const button = new EventTarget();
    button.style = {};
    const browser = new EventTarget();
    const network = { onLine: online };
    const outcomes = [];
    let reloads = 0;
    let probes = 0;
    let serial = 0;
    browser.location = { reload: () => reloads++ };
    const globals = {
        window: browser,
        navigator: network,
        document: {
            documentElement: { lang: "en" },
            createElement: () => button,
            getElementById: () => ({ after: () => {} }),
        },
        sessionStorage: {
            getItem: (key) => {
                if (!storage) throw new Error("storage denied");
                return values.get(key) ?? null;
            },
            setItem: (key, value) => values.set(key, value),
            removeItem: (key) => values.delete(key),
        },
        setTimeout: (callback, delay) => {
            const id = ++serial;
            timers.set(id, { callback, delay });
            return id;
        },
        clearTimeout: (id) => timers.delete(id),
        fetch: async (url, options) => {
            probes++;
            expect(url).toStartWith("/.within.website/x/cmd/anubis/static/");
            expect(options.method).toBe("HEAD");
            expect(options.cache).toBe("no-store");
            const outcome = outcomes.shift();
            if (outcome instanceof Error) throw outcome;
            return { ok: outcome === undefined || outcome === 200 };
        },
    };
    for (const [name, value] of Object.entries(globals)) {
        if (!originals.has(name)) {
            originals.set(
                name,
                Object.getOwnPropertyDescriptor(globalThis, name),
            );
        }
        Object.defineProperty(globalThis, name, {
            value,
            configurable: true,
            writable: true,
        });
    }
    return {
        browser,
        button,
        network,
        outcomes,
        values,
        timers,
        reloads: () => reloads,
        probes: () => probes,
        async tick() {
            const [id, { callback, delay }] = timers.entries().next().value;
            timers.delete(id);
            await callback();
            return delay;
        },
    };
}

test("challenge recovery waits for connectivity and origin reachability", async () => {
    const h = harness({ online: false });
    recoverChallenge("", "test-version");
    await h.tick();
    expect(h.probes()).toBe(0);
    h.outcomes.push(new TypeError("connection reset"), 503, 200);
    h.network.onLine = true;
    h.browser.dispatchEvent(new Event("online"));
    await Promise.resolve();
    expect(h.reloads()).toBe(0);
    expect(await h.tick()).toBe(2000);
    expect(h.reloads()).toBe(0);
    expect(await h.tick()).toBe(4000);
    expect(h.reloads()).toBe(1);
    expect(h.values.get("shareserver:anubis-retries")).toBe("1");
    expect(h.timers.size).toBe(0);
});

test("automatic navigation is bounded; manual retry and success reset it", async () => {
    for (const attempts of [0, 1, 2, 3]) {
        const h = harness({ attempts });
        recoverChallenge("", "test-version");
        if (attempts < 3) {
            await h.tick();
            expect(h.reloads()).toBe(1);
            expect(h.values.get("shareserver:anubis-retries")).toBe(
                String(attempts + 1),
            );
        } else {
            expect(h.timers.size).toBe(0);
            h.button.dispatchEvent(new Event("click"));
            expect(h.reloads()).toBe(1);
            expect(h.values.size).toBe(0);
        }
        resetChallengeRecovery();
        expect(h.values.size).toBe(0);
    }
});

test("blocked storage never enables unaccounted automatic reloads", () => {
    const h = harness({ storage: false });
    recoverChallenge("", "test-version");
    expect(h.timers.size).toBe(0);
    h.button.dispatchEvent(new Event("click"));
    expect(h.reloads()).toBe(1);
});
