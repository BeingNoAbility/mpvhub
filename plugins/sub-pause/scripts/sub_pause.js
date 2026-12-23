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
mp.options.read_options(opts, "sub_pause");

var enabled = !!opts["auto-pause"];
var blindMode = !!opts["blind-mode"];
var isPeeking = false;
var peekTimer = null;

var lastSubText = "";
var lastSubStart = 0;
var currentLinePos = null;
var prevLinePos = null;
var prevLineText = "";
var suppressedUntil = 0;

function publishState() {
    mp.set_property("user-data/mpvhub-sub-pause-enabled", enabled ? "yes" : "no");
    mp.set_property("user-data/mpvhub-sub-pause-mode", String(opts["pause-mode"] || "end"));
    mp.set_property("user-data/mpvhub-sub-pause-blind", blindMode ? "yes" : "no");
    mp.set_property("user-data/mpvhub-sub-pause-peeking", isPeeking ? "yes" : "no");
}

function nowSec() {
    return mp.get_time();
}

function captureCurrentLinePos() {
    var subStart = mp.get_property_number("sub-start");
    if (typeof subStart === "number" && isFinite(subStart) && subStart >= 0) {
        return subStart;
    }
    var pos = mp.get_property_number("time-pos");
    if (typeof pos === "number" && isFinite(pos) && pos >= 0) {
        return pos;
    }
    return null;
}

function onSubTextChange(_, val) {
    var text = (typeof val === "string") ? val.replace(/^\s+|\s+$/g, "") : "";
    var t = nowSec();

    if (lastSubText !== "" && text !== lastSubText) {
        if (currentLinePos !== null) {
            prevLinePos = currentLinePos;
            prevLineText = lastSubText;
        }
    }

    if (!enabled) {
        if (text !== "" && text !== lastSubText) {
            lastSubStart = t;
            currentLinePos = captureCurrentLinePos();
        } else if (text === "") {
            currentLinePos = null;
        }
        lastSubText = text;
        return;
    }
    if (t < suppressedUntil) {
        if (text !== "" && text !== lastSubText) {
            lastSubStart = t;
            currentLinePos = captureCurrentLinePos();
        } else if (text === "") {
            currentLinePos = null;
        }
        lastSubText = text;
        return;
    }
    var mode = String(opts["pause-mode"] || "end");
    var minDur = Number(opts["min-duration"]) || 0;

    if (mode === "start") {
        if (text !== "" && text !== lastSubText) {
            mp.set_property_bool("pause", true);
            mp.set_property("user-data/mpvhub-sub-pause-last-trigger", text);
        }
    } else {
        // Default "end" mode: trigger when a non-empty subtitle line finishes or changes
        if (lastSubText !== "" && text !== lastSubText && (t - lastSubStart) >= minDur) {
            mp.set_property_bool("pause", true);
            mp.set_property("user-data/mpvhub-sub-pause-last-trigger", lastSubText);
        }
    }

    if (text !== "" && text !== lastSubText) {
        lastSubStart = t;
        currentLinePos = captureCurrentLinePos();
    } else if (text === "") {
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
    showColoredOSD("Sub-Pause: " + (enabled ? "ON (" + opts["pause-mode"] + ")" : "OFF"), 1.5);
}

function resumeLine() {
    suppressedUntil = nowSec() + 0.35;
    mp.set_property_bool("pause", false);
}

function replayLine() {
    var target = null;
    if (lastSubText !== "" && currentLinePos !== null) {
        target = currentLinePos;
    } else if (prevLinePos !== null) {
        target = prevLinePos;
    } else {
        var subStart = mp.get_property_number("sub-start");
        if (typeof subStart === "number" && isFinite(subStart) && subStart >= 0) {
            target = subStart;
        }
    }

    suppressedUntil = nowSec() + 0.30;
    if (target !== null) {
        var pad = Number(opts["replay-padding"]);
        if (!isFinite(pad) || pad < 0) pad = 0.05;
        var seekTo = Math.max(0, target - pad);
        mp.set_property_number("time-pos", seekTo);
        mp.set_property_bool("pause", false);
        mp.set_property("user-data/mpvhub-sub-pause-last-replay", seekTo.toFixed(2));
        showColoredOSD("Replay line (" + seekTo.toFixed(1) + "s)", 1.2);
    } else {
        mp.commandv("sub-seek", "0");
        mp.set_property_bool("pause", false);
        mp.set_property("user-data/mpvhub-sub-pause-last-replay", "sub-seek");
        showColoredOSD("Replay subtitle line", 1.2);
    }
}

function toggleBlindMode() {
    clearPeekTimer();
    isPeeking = false;
    blindMode = !blindMode;
    mp.set_property_bool("sub-visibility", !blindMode);
    publishState();
    showColoredOSD("Blind Mode: " + (blindMode ? "ON (Subtitles Hidden)" : "OFF"), 1.5);
}

function peekSubtitle() {
    var subVis = mp.get_property_bool("sub-visibility");
    if (!blindMode && subVis && !isPeeking) {
        showColoredOSD("Subtitles visible (Alt+h for Blind Mode)", 1.5);
        return;
    }
    var durSec = Number(opts["peek-duration"]);
    if (!isFinite(durSec) || durSec <= 0) durSec = 2.5;
    if (durSec > 30) durSec = 30;

    clearPeekTimer();
    isPeeking = true;
    mp.set_property_bool("sub-visibility", true);
    publishState();
    showColoredOSD("Peek (" + durSec.toFixed(1) + "s)", 1.0);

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

mp.observe_property("sub-text", "string", onSubTextChange);
mp.register_event("file-loaded", function () {
    clearPeekTimer();
    isPeeking = false;
    lastSubText = "";
    lastSubStart = nowSec();
    currentLinePos = null;
    prevLinePos = null;
    prevLineText = "";
    applyBlindVisibility();
    publishState();
});

if (opts["toggle-key"] && opts["toggle-key"] !== "") {
    mp.add_key_binding(opts["toggle-key"], "mpvhub-sub-pause-toggle", toggleEnabled);
}
if (opts["resume-key"] && opts["resume-key"] !== "") {
    mp.add_key_binding(opts["resume-key"], "mpvhub-sub-pause-resume", resumeLine);
}
if (opts["replay-key"] && opts["replay-key"] !== "") {
    mp.add_key_binding(opts["replay-key"], "mpvhub-sub-pause-replay", replayLine);
}
if (opts["peek-key"] && opts["peek-key"] !== "") {
    mp.add_key_binding(opts["peek-key"], "mpvhub-sub-pause-peek", peekSubtitle);
}

mp.register_script_message("mpvhub-sub-pause-toggle", toggleEnabled);
mp.register_script_message("mpvhub-sub-pause-resume", resumeLine);
mp.register_script_message("mpvhub-sub-pause-replay", replayLine);
mp.register_script_message("mpvhub-sub-pause-blind-toggle", toggleBlindMode);
mp.register_script_message("mpvhub-sub-pause-peek", peekSubtitle);

applyBlindVisibility();
publishState();
