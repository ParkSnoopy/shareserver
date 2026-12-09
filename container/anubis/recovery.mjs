const retryKey = "shareserver:anubis-retries";

export function resetChallengeRecovery() {
    try {
        sessionStorage.removeItem(retryKey);
    } catch {
        // Storage can be disabled independently of cookies.
    }
}

export function recoverChallenge(basePrefix, version) {
    const retry = document.createElement("button");
    retry.id = "anubis-retry";
    retry.type = "button";
    retry.style.minHeight = "44px";
    retry.style.minWidth = "44px";
    const lang = navigator.language || document.documentElement.lang;
    retry.textContent = lang.startsWith("ko")
        ? "다시 시도"
        : lang.startsWith("zh")
          ? "重試"
          : "Retry";
    retry.addEventListener("click", () => {
        resetChallengeRecovery();
        window.location.reload();
    });
    document.getElementById("status").after(retry);

    let attempts;
    try {
        attempts = Number(sessionStorage.getItem(retryKey) || "0");
    } catch {
        return; // Without persistent accounting, only retry on user action.
    }
    if (!Number.isInteger(attempts) || attempts < 0 || attempts >= 3) return;

    let delay = 1000;
    const reconnect = async () => {
        if (!navigator.onLine) {
            window.addEventListener("online", reconnect, { once: true });
            return;
        }
        const controller = new AbortController();
        const timeout = setTimeout(() => controller.abort(), 10000);
        let reachable = false;
        try {
            const response = await fetch(
                `${basePrefix}/.within.website/x/cmd/anubis/static/js/main.mjs?cacheBuster=${encodeURIComponent(version)}`,
                {
                    method: "HEAD",
                    cache: "no-store",
                    signal: controller.signal,
                },
            );
            reachable = response.ok;
        } catch {
            // An online event does not guarantee DNS, TLS or origin reachability.
        } finally {
            clearTimeout(timeout);
        }
        if (!reachable) {
            delay = Math.min(delay * 2, 30000);
            setTimeout(reconnect, delay);
            return;
        }
        try {
            sessionStorage.setItem(retryKey, String(attempts + 1));
        } catch {
            return;
        }
        // Obtain new challenge metadata after IP changes; retain query/fragment.
        window.location.reload();
    };
    setTimeout(reconnect, delay);
}
