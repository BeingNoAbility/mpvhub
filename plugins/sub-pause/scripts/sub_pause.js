// mpvhub/sub-pause — Clean-room L1 MuJS (.js) language-listening helper for vanilla mpv (>= 0.37).
// Inspired by benjamin-v/sub-pause (MIT). Zero optionsSchema required: mpvhub scans read_options automatically!
"use strict";

var opts = {
    // Enable automatic pause at the end of each subtitle line
    "auto-pause": false,
    // Pause timing: "end" pauses as subtitle disappears, "start" pauses when a new line appears
    "pause-mode": "end",
    // Minimum subtitle duration in seconds before auto-pause triggers
    "min-duration": 0.25,
    // OSD message language: "auto" (follows mpvhub), "zh-CN", or "en"
    "osd-language": "auto",
    // Highlight OSD color for status feedback
    "osd-color": "#5FA8FF",
    // Start in blind-listening mode (hide subtitle rendering while keeping subtitle tracking active)
    "blind-mode": false,
    // Seconds to temporarily reveal subtitles when peeking in blind mode
    "peek-duration": 2.5,
    // Lead-in padding in seconds when replaying a subtitle sentence
    "replay-padding": 0.05,
    // Optional direct key override (recommended: use managed inputBindings in input.conf)
    "toggle-key": "",
    // Optional direct resume key override
    "resume-key": "",
    // Optional direct sentence-replay key override
    "replay-key": "",
    // Optional direct subtitle-peek key override
    "peek-key": "",
};

var mpvhubLocale = "";
var enabled = false;
var blindMode = false;
var isPeeking = false;
var peekTimer = null;

var lastSubText = "";
var lastSubStartMedia = null;
var currentLinePos = null;
var prevLinePos = null;
var prevLineText = "";
var pausedLinePos = null;
var sawAutoPause = false;
var suppressedUntil = 0;

var boundKeys = {
    toggle: "",
    resume: "",
    replay: "",
    peek: "",
};

function normalizeLang(raw) {
    if (typeof raw !== "string") return null;
    var low = raw.replace(/^\s+|\s+$/g, "").toLowerCase();
    if (!low) return null;
    if (low.indexOf("zh") === 0) return "zh-CN";
    if (low.indexOf("en") === 0) return "en";
    return null;
}

function resolveLang() {
    var pref = String(opts["osd-language"] || "auto").replace(/^\s+|\s+$/g, "");
    var low = pref.toLowerCase();
    if (low !== "" && low !== "auto") {
        return normalizeLang(pref) || "en";
    }
    var live = mpvhubLocale;
    if (typeof live !== "string" || live === "") {
        live = mp.get_property_native("user-data/mpvhub-locale");
    }
    return normalizeLang(live) || "en";
}

function trToggleOn(mode) {
    if (resolveLang() === "zh-CN") {
        var m = (mode === "start") ? "句首暂停" : "句末暂停";
        return "字幕自动暂停：开（" + m + "）";
    }
    return "Sub-Pause: ON (" + mode + ")";
}

function trToggleOff() {
    return resolveLang() === "zh-CN" ? "字幕自动暂停：关" : "Sub-Pause: OFF";
}

function trReplayAt(secText) {
    return resolveLang() === "zh-CN"
        ? "复读台词（" + secText + "s）"
        : "Replay line (" + secText + "s)";
}

function trReplayFallback() {
    return resolveLang() === "zh-CN" ? "复读当前字幕句" : "Replay subtitle line";
}

function trBlindState(isOn) {
    if (resolveLang() === "zh-CN") {
        return isOn ? "盲听模式：开（已隐藏字幕）" : "盲听模式：关（恢复显示字幕）";
    }
    return "Blind Mode: " + (isOn ? "ON (Subtitles Hidden)" : "OFF");
}

function trSubAlreadyVisible() {
    return resolveLang() === "zh-CN"
        ? "当前字幕已显示（按 Alt+h 切换盲听模式）"
        : "Subtitles visible (Alt+h for Blind Mode)";
}

function trPeek(secText) {
    return resolveLang() === "zh-CN"
        ? "临时偷看字幕（" + secText + "s）"
        : "Peek (" + secText + "s)";
}

function publishState() {
    mp.set_property("user-data/mpvhub-sub-pause-enabled", enabled ? "yes" : "no");
    mp.set_property("user-data/mpvhub-sub-pause-mode", String(opts["pause-mode"] || "end"));
    mp.set_property("user-data/mpvhub-sub-pause-blind", blindMode ? "yes" : "no");
    mp.set_property("user-data/mpvhub-sub-pause-peeking", isPeeking ? "yes" : "no");
}

function nowSec() {
    return mp.get_time();
}

function mediaPos() {
    var pt = mp.get_property_number("playback-time");
    if (typeof pt === "number" && isFinite(pt) && pt >= 0) {
        return pt;
    }
    var tp = mp.get_property_number("time-pos");
    if (typeof tp === "number" && isFinite(tp) && tp >= 0) {
        return tp;
    }
    return null;
}

function captureCurrentLinePos() {
    var subStart = mp.get_property_number("sub-start");
    if (typeof subStart === "number" && isFinite(subStart) && subStart >= 0) {
        return subStart;
    }
    return mediaPos();
}

function onSubTextChange(_, val) {
    var text = (typeof val === "string") ? val.replace(/^\s+|\s+$/g, "") : "";
    var t = nowSec();
    var mNow = mediaPos();
    var completedPos = null;

    if (lastSubText !== "" && text !== lastSubText) {
        if (currentLinePos !== null) {
            completedPos = currentLinePos;
            prevLinePos = currentLinePos;
            prevLineText = lastSubText;
        }
    }

    if (!enabled) {
        if (text !== "" && text !== lastSubText) {
            lastSubStartMedia = mNow;
            currentLinePos = captureCurrentLinePos();
        } else if (text === "") {
            lastSubStartMedia = null;
            currentLinePos = null;
        }
        lastSubText = text;
        return;
    }
    if (t < suppressedUntil) {
        if (text !== "" && text !== lastSubText) {
            lastSubStartMedia = mNow;
            currentLinePos = captureCurrentLinePos();
        } else if (text === "") {
            lastSubStartMedia = null;
            currentLinePos = null;
        }
        lastSubText = text;
        return;
    }
    var mode = String(opts["pause-mode"] || "end");
    var minDur = Number(opts["min-duration"]);
    if (!isFinite(minDur) || minDur < 0) minDur = 0;

    if (mode === "start") {
        if (text !== "" && text !== lastSubText) {
            pausedLinePos = null;
            sawAutoPause = false;
            mp.set_property_bool("pause", true);
            mp.set_property("user-data/mpvhub-sub-pause-last-trigger", text);
        }
    } else {
        // Default "end" mode: trigger when a non-empty subtitle line finishes or changes,
        // measuring subtitle duration in media playback time so manual pauses never inflate duration.
        var elapsed = null;
        if (lastSubStartMedia !== null && mNow !== null) {
            elapsed = mNow - lastSubStartMedia;
        } else if (minDur <= 0) {
            elapsed = 0;
        }
        if (lastSubText !== "" && text !== lastSubText && elapsed !== null && elapsed >= minDur) {
            pausedLinePos = completedPos;
            sawAutoPause = false;
            mp.set_property_bool("pause", true);
            mp.set_property("user-data/mpvhub-sub-pause-last-trigger", lastSubText);
        }
    }

    if (text !== "" && text !== lastSubText) {
        lastSubStartMedia = mNow;
        currentLinePos = captureCurrentLinePos();
    } else if (text === "") {
        lastSubStartMedia = null;
        currentLinePos = null;
    }
    lastSubText = text;
}

function showColoredOSD(msg, dur) {
    var hex = String(opts["osd-color"] || "").replace(/^#/, "");
    if (/^[0-9a-fA-F]{6}$/.test(hex)) {
        var bgr = hex.slice(4, 6) + hex.slice(2, 4) + hex.slice(0, 2);
        var p0 = mp.get_property("osd-ass-cc/0") || "";
        var p1 = mp.get_property("osd-ass-cc/1") || "";
        if (p0) {
            mp.osd_message(p0 + "{\\c&H" + bgr + "&}" + msg + p1, dur || 1.5);
            return;
        }
    }
    mp.osd_message(msg, dur || 1.5);
}

function clearPeekTimer() {
    if (peekTimer !== null) {
        clearTimeout(peekTimer);
        peekTimer = null;
    }
}

function applyBlindVisibility() {
    if (blindMode && !isPeeking) {
        mp.set_property_bool("sub-visibility", false);
    }
}

function toggleEnabled() {
    enabled = !enabled;
    publishState();
    showColoredOSD(enabled ? trToggleOn(String(opts["pause-mode"] || "end")) : trToggleOff(), 1.5);
}

function resumeLine() {
    pausedLinePos = null;
    sawAutoPause = false;
    suppressedUntil = nowSec() + 0.35;
    mp.set_property_bool("pause", false);
}

function replayLine() {
    var isPaused = mp.get_property_bool("pause", false);
    var target = null;
    if (isPaused && pausedLinePos !== null) {
        // Seamless back-to-back subtitle auto-pause: replay the line that just completed (Line 1), not Line 2.
        target = pausedLinePos;
    } else if (lastSubText !== "" && currentLinePos !== null) {
        target = currentLinePos;
    } else if (prevLinePos !== null) {
        target = prevLinePos;
    } else {
        var subStart = mp.get_property_number("sub-start");
        if (typeof subStart === "number" && isFinite(subStart) && subStart >= 0) {
            target = subStart;
        }
    }

    pausedLinePos = null;
    sawAutoPause = false;
    suppressedUntil = nowSec() + 0.30;
    if (target !== null) {
        var pad = Number(opts["replay-padding"]);
        if (!isFinite(pad) || pad < 0) pad = 0.05;
        var seekTo = Math.max(0, target - pad);
        mp.set_property_number("time-pos", seekTo);
        mp.set_property_bool("pause", false);
        mp.set_property("user-data/mpvhub-sub-pause-last-replay", seekTo.toFixed(2));
        showColoredOSD(trReplayAt(seekTo.toFixed(1)), 1.2);
    } else {
        mp.commandv("sub-seek", "0");
        mp.set_property_bool("pause", false);
        mp.set_property("user-data/mpvhub-sub-pause-last-replay", "sub-seek");
        showColoredOSD(trReplayFallback(), 1.2);
    }
}

function toggleBlindMode() {
    clearPeekTimer();
    isPeeking = false;
    blindMode = !blindMode;
    mp.set_property_bool("sub-visibility", !blindMode);
    publishState();
    showColoredOSD(trBlindState(blindMode), 1.5);
}

function peekSubtitle() {
    var subVis = mp.get_property_bool("sub-visibility");
    if (!blindMode && subVis && !isPeeking) {
        showColoredOSD(trSubAlreadyVisible(), 1.5);
        return;
    }
    var durSec = Number(opts["peek-duration"]);
    if (!isFinite(durSec) || durSec <= 0) durSec = 2.5;
    if (durSec > 30) durSec = 30;

    clearPeekTimer();
    isPeeking = true;
    mp.set_property_bool("sub-visibility", true);
    publishState();
    showColoredOSD(trPeek(durSec.toFixed(1)), 1.0);

    peekTimer = setTimeout(function () {
        peekTimer = null;
        isPeeking = false;
        if (blindMode) {
            mp.set_property_bool("sub-visibility", false);
        } else {
            // Restore previously hidden state if user hid subtitles manually before peeking
            mp.set_property_bool("sub-visibility", false);
        }
        publishState();
    }, Math.round(durSec * 1000));
}

function syncSingleKey(slot, optKey, bindingName, handler) {
    var desired = String(opts[optKey] || "").replace(/^\s+|\s+$/g, "");
    if (desired === boundKeys[slot]) {
        return;
    }
    if (boundKeys[slot] !== "") {
        mp.remove_key_binding(bindingName);
        boundKeys[slot] = "";
    }
    if (desired !== "") {
        mp.add_key_binding(desired, bindingName, handler);
        boundKeys[slot] = desired;
    }
}

function syncKeyBindings() {
    syncSingleKey("toggle", "toggle-key", "mpvhub-sub-pause-toggle", toggleEnabled);
    syncSingleKey("resume", "resume-key", "mpvhub-sub-pause-resume", resumeLine);
    syncSingleKey("replay", "replay-key", "mpvhub-sub-pause-replay", replayLine);
    syncSingleKey("peek", "peek-key", "mpvhub-sub-pause-peek", peekSubtitle);
}

function onOptsUpdate(changed) {
    if (!changed || changed["auto-pause"]) {
        enabled = !!opts["auto-pause"];
    }
    if (!changed || changed["blind-mode"]) {
        var nextBlind = !!opts["blind-mode"];
        if (nextBlind !== blindMode) {
            clearPeekTimer();
            isPeeking = false;
            blindMode = nextBlind;
            mp.set_property_bool("sub-visibility", !blindMode);
        }
    }
    if (!changed || changed["toggle-key"] || changed["resume-key"] || changed["replay-key"] || changed["peek-key"]) {
        syncKeyBindings();
    }
    publishState();
}

function syncFromScriptOpts() {
    var raw = mp.get_property_native("script-opts");
    if (!raw || typeof raw !== "object") {
        publishState();
        return;
    }
    var prefix = "sub_pause-";
    var changed = {};
    var anyChanged = false;
    var k;
    for (k in opts) {
        if (!opts.hasOwnProperty(k)) continue;
        var fullKey = prefix + k;
        if (!raw.hasOwnProperty(fullKey)) continue;
        var v = raw[fullKey];
        var cur = opts[k];
        var nextVal = cur;
        if (typeof cur === "boolean") {
            var low = String(v).toLowerCase();
            if (low === "yes" || low === "true" || low === "1") nextVal = true;
            else if (low === "no" || low === "false" || low === "0") nextVal = false;
        } else if (typeof cur === "number") {
            var num = Number(v);
            if (isFinite(num)) nextVal = num;
        } else {
            nextVal = String(v);
        }
        if (nextVal !== cur) {
            opts[k] = nextVal;
            changed[k] = true;
            anyChanged = true;
        }
    }
    if (anyChanged) {
        onOptsUpdate(changed);
    } else {
        publishState();
    }
}

var initLocale = mp.get_property_native("user-data/mpvhub-locale");
if (typeof initLocale === "string") {
    mpvhubLocale = initLocale;
}
mp.observe_property("user-data/mpvhub-locale", "native", function (_, val) {
    mpvhubLocale = (typeof val === "string") ? val : "";
});

mp.options.read_options(opts, "sub_pause", onOptsUpdate);
enabled = !!opts["auto-pause"];
blindMode = !!opts["blind-mode"];
syncKeyBindings();

mp.observe_property("sub-text", "string", onSubTextChange);
mp.observe_property("pause", "bool", function (_, paused) {
    if (paused === true && pausedLinePos !== null) {
        sawAutoPause = true;
    } else if (paused === false && sawAutoPause) {
        pausedLinePos = null;
        sawAutoPause = false;
    }
});
mp.register_event("seek", function () {
    lastSubText = "";
    lastSubStartMedia = null;
    currentLinePos = null;
    pausedLinePos = null;
    sawAutoPause = false;
});
mp.register_event("playback-restart", function () {
    if (lastSubText === "") {
        var cur = mp.get_property("sub-text");
        var text = (typeof cur === "string") ? cur.replace(/^\s+|\s+$/g, "") : "";
        if (text !== "") {
            lastSubText = text;
            lastSubStartMedia = mediaPos();
            currentLinePos = captureCurrentLinePos();
        }
    }
});
mp.register_event("file-loaded", function () {
    clearPeekTimer();
    isPeeking = false;
    lastSubText = "";
    lastSubStartMedia = null;
    currentLinePos = null;
    prevLinePos = null;
    prevLineText = "";
    pausedLinePos = null;
    sawAutoPause = false;
    applyBlindVisibility();
    publishState();
});

mp.register_script_message("mpvhub-script-opts-updated", function (name) {
    if (!name || name === "sub_pause") {
        syncFromScriptOpts();
    }
});

mp.register_script_message("mpvhub-sub-pause-toggle", toggleEnabled);
mp.register_script_message("mpvhub-sub-pause-resume", resumeLine);
mp.register_script_message("mpvhub-sub-pause-replay", replayLine);
mp.register_script_message("mpvhub-sub-pause-blind-toggle", toggleBlindMode);
mp.register_script_message("mpvhub-sub-pause-peek", peekSubtitle);

applyBlindVisibility();
publishState();
