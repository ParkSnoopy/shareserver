import { translate } from "./i18n.js";

// fmtBytes renders byte counts in compact binary units for terminal UI text.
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
        this.reset();
    }

    // reset clears visible lines and stops delayed or pulsing updates.
    reset() {
        if (this.timer) clearTimeout(this.timer);
        if (this._pulseTimers)
            for (const timer of this._pulseTimers) clearInterval(timer);
        this.phase = null;
        this.finished = false;
        this.seen = new Set();
        this.pending = null;
        this.timer = null;
        this._pulseTimers = new Set();
        this.pulses = new Map();
        this.t0 = performance.now();
        this.el.textContent = "";
        this.el.hidden = true;
    }

    // bar renders a fixed-width text progress bar.
    bar(p) {
        const w = 20;
        const n = Math.max(0, Math.min(w, Math.round(p * w)));
        return `[${"#".repeat(n)}${" ".repeat(w - n)}]`;
    }

    render(line) {
        this.el.hidden = false;
        this.el.textContent = line;
    }

    start(phase) {
        this.cancelPending();
        this.phase = phase;
        this.seen.add(phase);
        this.finished = false;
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
        const p = total ? done / total : 0;
        const label = translate(`phase.${phase}`);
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
        const state = `${translate("state.failed")}: ${msg}`;
        this.render(
            total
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
