import { downloadPasswordHash, encryptBlob } from "./crypto.js";
import { initI18n, onLanguageChange, translate } from "./i18n.js";
import { settlePasswordInput } from "./ime.js";
import { fmtBytes, Progress } from "./progress.js";
import { canPreview, filesToZip } from "./zip.js";

await initI18n();

const form = document.getElementById("uploadForm");
const maxBytes = Number(form.dataset.maxBytes || 0);
const filesEl = document.getElementById("files");
const titleEl = form.elements.title;
const passwordEl = document.getElementById("uploadPassword");
const adminMessageEl = document.getElementById("adminMessage");
const visibilityEl = document.getElementById("visibility");
const privateKeyLabel = document.getElementById("privateKeyLabel");
const privateKey = document.getElementById("privateKey");
const privateKeyRow = document.getElementById("privateKeyRow");

const progress = new Progress(document.getElementById("progress"));
const result = document.getElementById("result");
const submit = form.querySelector('button[type="submit"]');
const submitLabel = submit.querySelector("[data-i18n]");
const clip = document.getElementById("clip");
const clipbox = document.getElementById("clipbox");
const clipCollapse = document.getElementById("clipCollapse");
const dropzone = document.getElementById("dropzone");
const fileList = document.getElementById("fileList");
let clipFiles = [];
let clipPreviewURLs = [];
let passwordComposing = false;
let selectedFiles = [];

function debugLog(event, data = {}) {
    console.info(`[shareserver:upload] ${event}`, data);
}

// clearClipboardPreviews removes old clipboard object URLs and preview nodes.
function clearClipboardPreviews() {
    for (const url of clipPreviewURLs) URL.revokeObjectURL(url);
    clipPreviewURLs = [];
    for (const old of clipbox.querySelectorAll(".clip-preview")) old.remove();
}

const fileSize = document.getElementById("fileSize");

// syncVisibility shows private-key inputs only for private shares.
function syncVisibility() {
    const isPrivate = visibilityEl.value === "private";
    privateKeyRow.hidden = !isPrivate;
    privateKeyLabel.hidden = false;
    privateKey.hidden = false;
}

// basename turns a file path into the default share title without extension.
function basename(name) {
    return name
        .replace(/\\/g, "/")
        .split("/")
        .pop()
        .replace(/\.[^.]+$/, "");
}

// setDefaultTitle fills the title from the first selected file when the user left it blank.
function setDefaultTitle(files) {
    if (!titleEl.value && files.length) titleEl.value = basename(files[0].name);
}

// showClipboard renders media previews inside the editable clipbox without
// touching typed text: old previews are removed, the user's text stays, and
// new previews are appended after the text.
function showClipboard(files) {
    clipbox.classList.remove("clipbox-collapsed");
    clearClipboardPreviews();
    for (const file of files) {
        const wrap = document.createElement("div");
        wrap.className = "clip-preview";
        wrap.contentEditable = "false";
        wrap.append(previewClip(file));
        clipbox.append(wrap);
    }
    clipCollapse.hidden = files.length === 0;
    setDefaultTitle(files);
}

// previewClip renders an inline preview for a clipboard file: image/video/
// audio get native controls, pdf opens in an iframe, other previewable text
// shows as <pre>, and anything else shows name + size so the user still sees
// what was captured without dumping binary bytes into a text node.
function previewClip(file) {
    const mediaURL = () => {
        const url = URL.createObjectURL(file);
        clipPreviewURLs.push(url);
        return url;
    };
    const type = file.type || "";
    const name = file.name.toLowerCase();
    if (
        type.startsWith("image/") ||
        /\.(png|jpe?g|gif|webp|svg)$/i.test(name)
    ) {
        const img = new Image();
        img.src = mediaURL();
        img.alt = file.name;
        return img;
    }
    if (type.startsWith("video/") || /\.(mp4|webm|ogv)$/i.test(name)) {
        const v = document.createElement("video");
        v.src = mediaURL();
        v.controls = true;
        return v;
    }
    if (type.startsWith("audio/") || /\.(mp3|wav|weba)$/i.test(name)) {
        const a = document.createElement("audio");
        a.src = mediaURL();
        a.controls = true;
        return a;
    }
    if (type === "application/pdf" || name.endsWith(".pdf")) {
        const f = document.createElement("iframe");
        f.src = mediaURL();
        f.title = file.name;
        f.setAttribute("sandbox", "");
        return f;
    }
    if (
        canPreview(file.name, type) &&
        (type.startsWith("text/") || type === "application/json")
    ) {
        const pre = document.createElement("pre");
        file.text().then((text) => {
            pre.textContent = text;
        });
        return pre;
    }
    const info = document.createElement("div");
    info.className = "clip-binary";
    info.textContent = `${file.name} · ${fmtBytes(file.size)}`;
    return info;
}

// updateFileSize renders selected file names and their combined size.
function updateFileSize(files) {
    const sum = files.reduce((acc, f) => acc + f.size, 0);
    fileSize.textContent = files.length
        ? translate("upload.filesSummary", {
              bytes: fmtBytes(sum),
              count: files.length,
              noun: translate(
                  files.length === 1 ? "upload.fileOne" : "upload.fileMany",
              ),
          })
        : "";
    fileList.replaceChildren(
        ...files.map((file) => {
            const row = document.createElement("div");
            row.className = "selected-file-row";
            const name = document.createElement("span");
            name.className = "selected-file-name";
            name.textContent = file.name;
            const meta = document.createElement("span");
            meta.className = "selected-file-meta";
            meta.textContent = fmtBytes(file.size);
            row.append(name, meta);
            return row;
        }),
    );
}

// setFiles mirrors drag/drop selections into the real file input and UI summary.
function setFiles(files) {
    selectedFiles = files;
    const dt = new DataTransfer();
    for (const file of files) dt.items.add(file);
    filesEl.files = dt.files;
    setDefaultTitle(files);
    updateFileSize(files);
}

visibilityEl.addEventListener("change", syncVisibility);
filesEl.addEventListener("change", () => {
    setFiles([...filesEl.files]);
});

for (const eventName of ["dragenter", "dragover"]) {
    dropzone.addEventListener(eventName, (event) => {
        event.preventDefault();
        dropzone.classList.add("drag-over");
    });
}

for (const eventName of ["dragleave", "drop"]) {
    dropzone.addEventListener(eventName, () => {
        dropzone.classList.remove("drag-over");
    });
}

dropzone.addEventListener("drop", (event) => {
    event.preventDefault();
    const files = [...event.dataTransfer.files];
    if (files.length) setFiles(files);
});
clipCollapse.addEventListener("click", () => {
    clipbox.classList.toggle("clipbox-collapsed");
    clipCollapse.textContent = clipbox.classList.contains("clipbox-collapsed")
        ? translate("upload.expand")
        : translate("upload.collapse");
});

// mimeExt maps clipboard mime types to a real extension so non-image content
// (mp4, webm, mp3, pdf, ...) keeps a previewable, correctly-named file instead
// of being stamped clipboard-text-…txt.
const mimeExt = {
    "text/plain": "txt",
    "text/html": "html",
    "text/css": "css",
    "text/javascript": "js",
    "application/json": "json",
    "text/markdown": "md",
    "application/pdf": "pdf",
    "image/png": "png",
    "image/jpeg": "jpg",
    "image/gif": "gif",
    "image/webp": "webp",
    "image/svg+xml": "svg",
    "audio/mpeg": "mp3",
    "audio/wav": "wav",
    "audio/webm": "weba",
    "video/mp4": "mp4",
    "video/webm": "webm",
    "video/ogg": "ogv",
};
// clipboardName gives pasted binary content a timestamped previewable filename.
function clipboardName(type) {
    const stamp = new Date()
        .toISOString()
        .replace(/[-:]/g, "")
        .replace(/\.\d+Z$/, "Z");
    const ext = mimeExt[type] || (type.split("/")[1] || "bin").split("+")[0];
    const kind = type.startsWith("image/")
        ? "image"
        : type.startsWith("video/")
          ? "video"
          : type.startsWith("audio/")
            ? "audio"
            : "content";
    return `clipboard-${kind}-${stamp}.${ext}`;
}

// bestType picks the one type to keep from a clipboard item: prefer real
// binary content (image/video/audio/pdf) over text, and text/plain over
// text/html, so a copied image doesn't also spawn an html sidecar and a
// copied paragraph doesn't produce two files.
function bestType(types) {
    const rank = (t) =>
        t.startsWith("image/") ||
        t.startsWith("video/") ||
        t.startsWith("audio/") ||
        t === "application/pdf"
            ? 0
            : t === "text/plain"
              ? 1
              : t.startsWith("text/")
                ? 2
                : 3;
    return types.slice().sort((a, b) => rank(a) - rank(b))[0];
}

// insertTextAtCursor drops plain text into the editable clipbox at the caret,
// so "read clipboard" text becomes editable content (not a sealed file).
function insertTextAtCursor(text) {
    clipbox.focus();
    const sel = window.getSelection();
    if (!sel.rangeCount) {
        clipbox.append(document.createTextNode(text));
        return;
    }
    const range = sel.getRangeAt(0);
    if (!clipbox.contains(range.commonAncestorContainer)) {
        clipbox.append(document.createTextNode(text));
        return;
    }
    range.deleteContents();
    range.insertNode(document.createTextNode(text));
    range.collapse(false);
    sel.removeAllRanges();
    sel.addRange(range);
}

// clipText returns the user-typed text in the clipbox, excluding media
// previews. Uses the live (rendered) element's innerText so that <br> and
// <div> line breaks become \n (a detached clone falls back to textContent
// and loses them). Upload preserves typed text bytes exactly; preview-only
// normalization lives in share.js.
function clipText() {
    const previews = [
        ...clipbox.querySelectorAll(".clip-preview, .clip-binary"),
    ];
    const marks = previews.map((p) => {
        const m = new Text("");
        p.replaceWith(m);
        return [m, p];
    });
    // biome-ignore lint/performance/useDomNodeTextContent: textContent drops the <br> and <div> line breaks.
    const text = (clipbox.innerText || "").trim();
    for (const [m, p] of marks) m.replaceWith(p);
    return text;
}

clip.onclick = async () => {
    clipFiles = [];
    try {
        if (navigator.clipboard?.read) {
            const items = await navigator.clipboard.read();
            for (const item of items) {
                if (!item.types.length) continue;
                const type = bestType(item.types);
                const blob = await item.getType(type);
                if (type === "text/plain" || type === "text/html") {
                    // text clipboard content becomes editable text in the box,
                    // not a sealed file — user can keep editing it.
                    if (type === "text/plain")
                        insertTextAtCursor(await blob.text());
                    continue;
                }
                clipFiles.push(new File([blob], clipboardName(type), { type }));
            }
        } else if (navigator.clipboard?.readText) {
            const text = await navigator.clipboard.readText();
            if (text) insertTextAtCursor(text);
        }
        if (clipFiles.length) showClipboard(clipFiles);
        // no else: the box is always editable; placeholder guides when empty.
    } catch (err) {
        // clipboard blocked — leave the editable box as-is; user can type or paste.
        debugLog("clipboard-read-failed", {
            errorName: err?.name || "",
            errorMessage: err?.message || String(err),
        });
    }
};

// paste: only file items are captured as media (preventing the browser from
// inserting a broken file object). Text pastes natively into the editable box.
clipbox.addEventListener("paste", (event) => {
    const files = [...event.clipboardData.items]
        .filter((item) => item.kind === "file")
        .map((item) => item.getAsFile())
        .filter(Boolean);
    if (!files.length) return; // let text paste through natively
    event.preventDefault();
    clipFiles = files;
    showClipboard(clipFiles);
});

// uploadFormData sends the final archive with XHR upload progress callbacks.
function uploadFormData(out, size) {
    return new Promise((resolve, reject) => {
        const xhr = new XMLHttpRequest();
        // Register before open: some browsers miss upload events otherwise.
        xhr.upload.onprogress = (event) => {
            const loaded = Math.min(event.loaded, size);
            progress.set("upload", loaded, size, translate("state.sending"));
        };
        xhr.upload.onload = () => {
            // Sending all bytes is not confirmation that the share was saved.
            progress.set("upload", size, size, translate("state.working"));
        };
        xhr.onload = () => {
            if (xhr.status >= 200 && xhr.status < 300) {
                try {
                    const json = JSON.parse(xhr.responseText);
                    const url = new URL(json.url, location.origin);
                    if (
                        typeof json.url !== "string" ||
                        url.origin !== location.origin ||
                        !url.pathname.startsWith("/s/")
                    ) {
                        throw Error("invalid upload URL");
                    }
                    resolve(url.href);
                } catch (err) {
                    reject(err);
                }
                return;
            }
            progress.set(
                "upload",
                size,
                size,
                `${translate("state.failed")} ${xhr.status}`,
            );
            reject(
                Error(
                    translate("upload.uploadFailed", {
                        status: xhr.status,
                        message: xhr.responseText.trim() || xhr.statusText,
                        size: fmtBytes(size),
                    }),
                ),
            );
        };
        xhr.onerror = () => reject(Error("upload network error"));
        xhr.onabort = () => reject(Error("upload aborted"));
        xhr.open("POST", "/api/v0/upload");
        const csrf = form.elements.csrf?.value || "";
        if (csrf) xhr.setRequestHeader("X-CSRF-Token", csrf);
        xhr.send(out);
    });
}

form.onsubmit = async (event) => {
    event.preventDefault();
    if (submit.disabled) return;
    submit.disabled = true;
    submit.setAttribute("aria-busy", "true");
    submitLabel.dataset.i18n = "state.working";
    submitLabel.textContent = translate("state.working");
    let uploaded = false;
    result.textContent = "";
    progress.reset();
    try {
        await settlePasswordInput(passwordEl, () => passwordComposing);
        const fd = new FormData(form);
        const password = passwordEl.value;

        if (
            adminMessageEl &&
            new TextEncoder().encode(adminMessageEl.value).length >
                Number(adminMessageEl.dataset.maxBytes)
        ) {
            throw Error(
                translate("upload.messageTooLong", {
                    max: adminMessageEl.dataset.maxBytes,
                }),
            );
        }
        const files = [...filesEl.files, ...clipFiles];
        // Text is another archive entry, alongside picked files and pasted media.
        const text = clipText();
        if (text) {
            const stamp = new Date()
                .toISOString()
                .replace(/[-:]/g, "")
                .replace(/\.\d+Z$/, "Z");
            files.unshift(
                new File([text], `clipboard-text-${stamp}.txt`, {
                    type: "text/plain",
                }),
            );
        }
        if (!files.length) throw Error(translate("upload.noFile"));
        if (!fd.get("title")) fd.set("title", basename(files[0].name));
        const inputSize = files.reduce((sum, file) => sum + file.size, 0);
        const stopZip = progress.pulse(
            "zip",
            inputSize,
            translate("state.working"),
        );
        let blob;
        try {
            await progress.paint();
            ({ blob } = await filesToZip(files));
        } finally {
            stopZip();
        }
        progress.done("zip", inputSize);
        let cipherMeta;
        let passwordHash;
        if (password) {
            const zipSize = blob.size;
            const stopEncrypt = progress.pulse(
                "encrypt",
                zipSize,
                translate("state.working"),
            );
            try {
                await progress.paint();
                const enc = await encryptBlob(blob, password);
                blob = enc.blob;
                cipherMeta = JSON.stringify(enc.meta);
                passwordHash = await downloadPasswordHash(password);
            } finally {
                stopEncrypt();
            }
            progress.done("encrypt", zipSize);
        }
        if (maxBytes && blob.size > maxBytes) {
            const msg = translate("upload.tooLarge", {
                actual: fmtBytes(blob.size),
                max: fmtBytes(maxBytes),
            });
            progress.fail("upload", msg, blob.size, maxBytes);
            throw Error(msg);
        }
        progress.set("upload", 0, blob.size, translate("state.sending"));
        submitLabel.dataset.i18n = "state.sending";
        submitLabel.textContent = translate("state.sending");
        await progress.paint();
        const out = new FormData();
        for (const key of [
            "csrf",
            "title",
            "visibility",
            "private_key",
            "expiry_hours",
        ])
            out.append(key, fd.get(key) || "");
        if (form.elements.security_warning) {
            out.append("security_warning", fd.get("security_warning") || "0");
            out.append("admin_message", fd.get("admin_message") || "");
        }
        out.append("encrypted", password ? "1" : "0");
        if (password) {
            out.append("password_hash", passwordHash);
            out.append("cipher_meta", cipherMeta);
        }
        out.append("zip_manifest", "[]");
        out.append("blob", blob, "share.blob");
        const url = await uploadFormData(out, blob.size);
        uploaded = true;
        progress.done("upload", blob.size);
        // Keep a usable link if navigation is delayed, without enabling a repeat.
        const link = document.createElement("a");
        link.className = "cmd";
        link.href = url;
        link.textContent = url;
        result.replaceChildren(link);
        location.replace(url);
    } catch (err) {
        const msg = err.message || String(err);
        if (
            !msg.startsWith("upload failed ") &&
            !msg.startsWith("upload too large ")
        ) {
            progress.fail("upload", msg);
        }
        result.textContent = msg;
    } finally {
        submit.removeAttribute("aria-busy");
        submit.disabled = uploaded;
        submitLabel.dataset.i18n = uploaded ? "state.done" : "upload.start";
        submitLabel.textContent = translate(submitLabel.dataset.i18n);
    }
};

if (passwordEl) {
    passwordEl.addEventListener("compositionstart", () => {
        passwordComposing = true;
    });
    passwordEl.addEventListener("compositionend", () => {
        passwordComposing = false;
    });
}

syncVisibility();
onLanguageChange(() => {
    updateFileSize(selectedFiles);
    if (clipbox.classList.contains("clipbox-collapsed")) {
        clipCollapse.textContent = translate("upload.expand");
    }
});
