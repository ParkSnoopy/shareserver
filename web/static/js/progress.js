import { translate } from "./i18n.js";

// fmtBytes renders byte counts in compact binary units.
export function fmtBytes(n) {
    if (!n) return "0 B";
    const u = ["B", "KiB", "MiB", "GiB"];
    let i = 0;
    let x = n;
    while (x >= 1024 && i < u.length - 1) {
        x /= 1024;
        i++;
    }
    return `${x.toFixed(i ? 1 : 0)} ${u[i]}`;
}

// Progress renders only the current transfer phase, with throttled updates.
export class Progress {
    // constructor binds progress rendering to one DOM element.
    constructor(el) {
        this.el = el;
        this.output = el.querySelector?.("[data-progress-status]") || el;
        this.routes = [
            ...(el.querySelectorAll?.("[data-progress-route]") || []),
        ];
        this.reset();
    }

    // reset clears visible lines and stops delayed or pulsing updates.
    reset() {
        if (this.timer) clearTimeout(this.timer);
        if (this._pulseTimers)
            for (const timer of this._pulseTimers) clearInterval(timer);
        this.phase = null;
        this.finished = false;
        this.failed = false;
        this.seen = new Set();
        this.pending = null;
        this.timer = null;
        this._pulseTimers = new Set();
        this.pulses = new Map();
        this.t0 = performance.now();
        this.output.textContent = "";
        this.el.hidden = true;
        this.plan(this.routes[0]?.dataset.progressRoute.split(",") || []);
        if (this.route) this.el.dataset.journeyState = "idle";
    }

    // plan chooses the saved road for the work this transfer will actually do.
    plan(phases) {
        this.phases = phases;
        this.route = null;
        for (const route of this.routes) {
            route.hidden = route.dataset.progressRoute !== phases.join(",");
            if (!route.hidden) this.route = route;
            for (const car of route.querySelectorAll("[data-progress-car]")) {
                car.setAttribute("transform", "translate(32 65)");
            }
        }
    }

    // bar renders a fixed-width text progress bar.
    bar(p) {
        const w = 20;
        const n = Math.max(0, Math.min(w, Math.round(p * w)));
        return `[${"#".repeat(n)}${" ".repeat(w - n)}]`;
    }

    render(line) {
        this.el.hidden = false;
        this.output.textContent = line;
    }

    start(phase) {
        this.cancelPending();
        this.phase = phase;
        this.seen.add(phase);
        this.finished = false;
        this.failed = false;
        this.t0 = performance.now();
    }

    // paint lets the current phase reach the screen before the next work starts.
    async paint() {
        await new Promise((resolve) => {
            requestAnimationFrame(() => requestAnimationFrame(resolve));
        });
    }

    // line formats one transfer phase with percent, bytes, and state.
    line(phase, done, total, state) {
        const p = Math.max(0, Math.min(1, total ? done / total : 0));
        const label = translate(`phase.${phase}`);
        if (this.route) {
            const waiting = this.pulses.has(phase) && !this.finished;
            const last = this.phases.indexOf(phase) === this.phases.length - 1;
            const arrived = last && this.finished && !this.failed;
            this.el.dataset.journeyState = this.failed
                ? "failed"
                : arrived
                  ? "done"
                  : "moving";
            if (!this.failed) {
                const position = arrived
                    ? 1
                    : (this.phases.indexOf(phase) + (waiting ? 0 : p)) /
                      (this.phases.length + 1);
                const x = 32 + 296 * position;
                for (const car of this.route.querySelectorAll(
                    "[data-progress-car]",
                )) {
                    car.setAttribute("transform", `translate(${x} 65)`);
                }
            }
            if (this.failed && !total) return `${label} ${state}`;
            return waiting
                ? `${label} ${state}\n${fmtBytes(total)}`
                : `${label} ${Math.round(p * 100)}% ${state}\n${fmtBytes(done)} / ${fmtBytes(total)}`;
        }
        return `${label} ${Math.round(p * 100)}% ${state}\n${this.bar(p)}\n${fmtBytes(done)} / ${fmtBytes(total)}`;
    }

    cancelPending() {
        if (this.timer) clearTimeout(this.timer);
        this.timer = null;
        this.pending = null;
    }

    // set renders a phase's first update immediately, then throttles later updates.
    set(phase, done, total, state = "") {
        if (phase !== this.phase) {
            if (this.seen.has(phase)) return;
            this.start(phase);
            this.render(this.line(phase, done, total, state));
            this.el.scrollIntoView?.({ block: "nearest" });
            return;
        }
        if (this.finished) return;
        this.pending = { phase, done, total, state };
        if (this.timer) return;
        this.timer = setTimeout(() => this.flush(), 500);
    }

    // flush commits the latest queued update and estimates speed when no state is given.
    flush() {
        this.timer = null;
        if (!this.pending) return;
        const { phase, done, total, state } = this.pending;
        this.pending = null;
        const dt = Math.max(0.1, (performance.now() - this.t0) / 1000);
        const speed = done ? `${fmtBytes(done / dt)}/s` : state;
        this.render(this.line(phase, done, total, state || speed));
    }

    // fail freezes a phase in error state and cancels pending success updates.
    fail(phase, msg, done = 0, total = 0) {
        this.start(phase);
        this.finished = true;
        this.failed = true;
        const state = `${translate("state.failed")}: ${msg}`;
        this.render(
            total || this.route
                ? this.line(phase, done, total, state)
                : `${translate(`phase.${phase}`).padEnd(9)} ${this.bar(0)} ${state}`,
        );
    }

    // pulse shows bounded synthetic progress for work without byte callbacks.
    pulse(phase, total, state = "working") {
        const start = performance.now();
        this.pulses.set(phase, { total, start, state });
        const tick = () => {
            const meta = this.pulses.get(phase);
            if (!meta) return;
            const elapsed = (performance.now() - meta.start) / 1000;
            const p = Math.min(0.95, elapsed / 8);
            this.set(phase, Math.round(meta.total * p), meta.total, meta.state);
        };
        tick();
        const timer = setInterval(tick, 500);
        this._pulseTimers.add(timer);
        return () => {
            clearInterval(timer);
            this._pulseTimers.delete(timer);
            this.pulses.delete(phase);
        };
    }

    // state relabels an active pulse and re-renders immediately so a mode
    // change (e.g. native -> pure-JS decrypt fallback) shows without waiting
    // for the next pulse tick. No-op when the phase is not pulsing or has failed.
    state(phase, newState) {
        if (phase !== this.phase || this.finished) return;
        const meta = this.pulses.get(phase);
        if (!meta) return;
        meta.state = newState;
        const elapsed = (performance.now() - meta.start) / 1000;
        const p = Math.min(0.95, elapsed / 8);
        this.cancelPending();
        this.render(
            this.line(phase, Math.round(meta.total * p), meta.total, newState),
        );
    }

    // done marks a phase complete and prevents stale queued updates from overwriting it.
    done(phase, total) {
        if (this.seen.has(phase) && (phase !== this.phase || this.finished))
            return;
        this.start(phase);
        this.finished = true;
        this.render(this.line(phase, total, total, translate("state.done")));
    }
}
