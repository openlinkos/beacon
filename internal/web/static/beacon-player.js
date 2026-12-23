// Starts asciinema-player on the session page. The page carries no inline script (its
// Content-Security-Policy forbids them), so the recording's address and the texts come from data
// attributes of the player's element.
(function () {
  "use strict";
  var el = document.getElementById("player");
  if (!el) {
    return;
  }
  var note = document.getElementById("player-note");
  var say = function (text) {
    if (note) {
      note.textContent = text;
    }
  };
  var src = el.getAttribute("data-src");
  if (!src) {
    return;
  }
  if (typeof AsciinemaPlayer === "undefined") {
    say(el.getAttribute("data-error") || "");
    return;
  }
  var options = {
    fit: "width",
    preload: true,
    idleTimeLimit: 2,
    controls: true,
    terminalFontFamily: "'Geist Mono', ui-monospace, SFMono-Regular, Menlo, Consolas, 'Liberation Mono', monospace"
  };
  // start plays source, the recording's address or its text.
  var start = function (source) {
    var player;
    try {
      player = AsciinemaPlayer.create(source, el, options);
    } catch (e) {
      say(el.getAttribute("data-error") || "");
      return;
    }
    if (player && typeof player.addEventListener === "function") {
      player.addEventListener("error", function () {
        say(el.getAttribute("data-error") || "");
      });
      player.addEventListener("playing", function () {
        say("");
      });
    }
  };
  // A link made from a command names its second of the session (#t=SECONDS), and the film starts just before it, as
  // the console's does (frontend/src/areas/access/film.ts). The player counts startAt without the idle stretches it
  // cut before that second, so one in the middle of such a stretch is given as the last the film shows of it.
  var moment = /^#t=(\d+(?:\.\d+)?)$/.exec(location.hash);
  if (!moment) {
    start(src);
    return;
  }
  var startAt = function (cast, second) {
    var version = 0;
    var last = 0; // the last event at or before the second
    var time = 0;
    var lines = cast.split("\n");
    for (var i = 0; i < lines.length; i++) {
      var x;
      try {
        x = JSON.parse(lines[i]);
      } catch (e) {
        continue; // an empty line, a comment, or the end of a recording cut short
      }
      if (!Array.isArray(x)) {
        version = version || x.version || 0;
        continue;
      }
      time = version === 3 ? time + Number(x[0]) : Number(x[0]);
      if (time > second) {
        break;
      }
      last = time;
    }
    return last === 0 ? Math.min(second, options.idleTimeLimit) : last + Math.min(Math.max(0.001, second - last), options.idleTimeLimit);
  };
  fetch(src).then(function (r) {
    if (!r.ok) {
      throw new Error(r.statusText);
    }
    return r.text();
  }).then(function (cast) {
    options.startAt = startAt(cast, Math.max(0, Number(moment[1]) - 0.3));
    options.autoPlay = true;
    start({ data: cast });
  }).catch(function () {
    say(el.getAttribute("data-error") || "");
  });
})();
