// The csaw report page's script. The page reads whole without it: this adds
// the search and the filters, the buttons that copy a command, and what
// follows the pointer over the drawings.
//
// Everything the page shows came from project files and sources, which other
// people write. So this script never builds markup from text: it reads
// attributes and textContent, and writes textContent only.
(function () {
  "use strict";

  var doc = document;
  function all(selector, root) {
    return Array.prototype.slice.call((root || doc).querySelectorAll(selector));
  }
  function byId(id) { return doc.getElementById(id); }

  // A line a screen reader hears when something changes out of sight.
  var live = doc.createElement("p");
  live.className = "vh";
  live.setAttribute("role", "status");
  live.setAttribute("aria-live", "polite");
  doc.body.appendChild(live);
  function say(text) { live.textContent = text; }

  // ---- Buttons that copy -------------------------------------------------

  function copyText(text) {
    if (navigator.clipboard && navigator.clipboard.writeText) {
      return navigator.clipboard.writeText(text).catch(function () { return copyByHand(text); });
    }
    return copyByHand(text);
  }
  // Without the clipboard API, as in a page opened from a file in some
  // browsers: select the text in a field and ask the browser to copy it.
  function copyByHand(text) {
    return new Promise(function (resolve, reject) {
      var field = doc.createElement("textarea");
      field.value = text;
      field.setAttribute("readonly", "");
      field.className = "vh";
      doc.body.appendChild(field);
      field.select();
      var done = false;
      try { done = doc.execCommand("copy"); } catch (error) { done = false; }
      doc.body.removeChild(field);
      if (done) { resolve(); } else { reject(new Error("copy refused")); }
    });
  }

  all("button.copy").forEach(function (button) {
    var label = button.querySelector(".copy-label");
    var timer = 0;
    button.hidden = false;
    button.addEventListener("click", function () {
      var text = button.getAttribute("data-copy") || "";
      function show(word, heard) {
        label.textContent = word;
        button.classList.add("done");
        say(heard);
        window.clearTimeout(timer);
        timer = window.setTimeout(function () {
          label.textContent = "Copy";
          button.classList.remove("done");
        }, 1800);
      }
      copyText(text).then(
        function () { show("Copied", "Copied " + text); },
        function () {
          // Leave the text selected, so one key press copies it.
          var code = button.parentNode.querySelector("code");
          if (code && window.getSelection) {
            var range = doc.createRange();
            range.selectNodeContents(code);
            var selection = window.getSelection();
            selection.removeAllRanges();
            selection.addRange(range);
          }
          show("Selected", "Could not copy. The text is selected: copy it with your keyboard.");
        }
      );
    });
  });

  // ---- The list of files: search, filters, order --------------------------

  var list = byId("file-list");
  var filesApi = null;
  if (list) {
    var rows = all("li.file", list);
    var search = byId("file-search");
    var kind = byId("file-kind");
    var source = byId("file-source");
    var state = byId("file-state");
    var reset = byId("file-reset");
    var counter = byId("file-count");
    var none = byId("file-none");
    var everything = counter.getAttribute("data-all") || "";

    var apply = function () {
      var words = search.value.toLowerCase().split(/\s+/).filter(Boolean);
      var shown = 0;
      rows.forEach(function (row) {
        var text = row.getAttribute("data-search") || "";
        var keep = (!kind.value || row.getAttribute("data-kind") === kind.value) &&
          (!source.value || row.getAttribute("data-source") === source.value) &&
          (!state.value || row.getAttribute("data-state") === state.value) &&
          words.every(function (word) { return text.indexOf(word) !== -1; });
        row.hidden = !keep;
        if (keep) { shown++; }
      });
      var filtered = Boolean(words.length || kind.value || source.value || state.value);
      counter.textContent = filtered ? shown + " of " + everything : everything;
      none.hidden = shown !== 0;
      reset.hidden = !filtered;
    };

    [search, kind, source, state].forEach(function (control) {
      control.addEventListener("input", apply);
      control.addEventListener("change", apply);
    });
    reset.addEventListener("click", function () {
      search.value = "";
      kind.value = source.value = state.value = "";
      apply();
      search.focus();
    });
    byId("file-controls").hidden = false;

    // The column heads put the list in order: once for up, again for down.
    var heads = all("button.sort");
    var compare = {
      tokens: function (a, b) {
        return Number(a.getAttribute("data-tokens")) - Number(b.getAttribute("data-tokens"));
      }
    };
    ["path", "source", "kind", "state"].forEach(function (key) {
      compare[key] = function (a, b) {
        var left = a.getAttribute("data-" + key) || "";
        var right = b.getAttribute("data-" + key) || "";
        return left < right ? -1 : left > right ? 1 : 0;
      };
    });
    heads.forEach(function (head) {
      head.disabled = false;
      head.addEventListener("click", function () {
        var key = head.getAttribute("data-sort");
        // Tokens start with the largest, which is what one looks for.
        var first = key === "tokens" ? "down" : "up";
        var other = first === "up" ? "down" : "up";
        var dir = head.getAttribute("data-dir") === first ? other : first;
        heads.forEach(function (each) {
          each.removeAttribute("data-dir");
          each.removeAttribute("aria-pressed");
        });
        head.setAttribute("data-dir", dir);
        head.setAttribute("aria-pressed", "true");
        var sign = dir === "up" ? 1 : -1;
        rows.sort(function (a, b) {
          return sign * compare[key](a, b) || compare.path(a, b);
        });
        rows.forEach(function (row) { list.appendChild(row); });
        say("Files in order of " + key + ", " + (dir === "up" ? "rising" : "falling"));
      });
    });

    // Other parts of the page pick files: a tile, a box of the drawing.
    filesApi = function (pick) {
      search.value = "";
      kind.value = pick.kind || "";
      source.value = pick.source || "";
      state.value = pick.state || "";
      // A value the list does not offer leaves its control on "all".
      apply();
      byId("files").scrollIntoView();
      counter.focus({ preventScroll: true });
    };
    counter.setAttribute("tabindex", "-1");

    all("a.tile-box[data-state]").forEach(function (tile) {
      tile.addEventListener("click", function (event) {
        event.preventDefault();
        filesApi({ state: tile.getAttribute("data-state") });
      });
    });
  }

  // ---- The drawings: what follows the pointer -----------------------------

  var tip = doc.createElement("div");
  tip.className = "tip";
  tip.hidden = true;
  tip.setAttribute("aria-hidden", "true");
  doc.body.appendChild(tip);
  var tips = typeof WeakMap === "function" ? new WeakMap() : null;

  // The words of each shape are in its <title>. Keep them for the tip and
  // take the element out, or the browser shows its own tip a second later.
  function claim(shape) {
    if (!tips) { return; }
    var title = null;
    for (var child = shape.firstElementChild; child; child = child.nextElementSibling) {
      if (child.tagName.toLowerCase() === "title") { title = child; break; }
    }
    if (!title) { return; }
    tips.set(shape, title.textContent);
    shape.removeChild(title);
  }
  function place(event) {
    var gap = 14;
    var width = tip.offsetWidth;
    var height = tip.offsetHeight;
    var x = event.clientX + gap;
    var y = event.clientY + gap;
    if (x + width > window.innerWidth - 8) { x = event.clientX - width - gap; }
    if (y + height > window.innerHeight - 8) { y = event.clientY - height - gap; }
    tip.style.left = Math.max(8, x) + "px";
    tip.style.top = Math.max(8, y) + "px";
  }
  function follow(shape) {
    claim(shape);
    if (!tips || !tips.has(shape)) { return; }
    shape.addEventListener("pointerenter", function (event) {
      tip.textContent = tips.get(shape);
      tip.hidden = false;
      place(event);
    });
    shape.addEventListener("pointermove", place);
    shape.addEventListener("pointerleave", function () { tip.hidden = true; });
  }
  all(".bar .seg, .bar .always, .bar .over, .bar .tick").forEach(follow);

  var flow = byId("flow-drawing");
  if (flow) {
    var bands = all(".band", flow);
    var nodes = all(".node", flow);
    var nodeOf = {};
    nodes.forEach(function (node) { nodeOf[node.getAttribute("data-node")] = node; });
    bands.forEach(follow);
    nodes.forEach(follow);

    var light = function (litBands) {
      flow.classList.add("picking");
      litBands.forEach(function (band) {
        band.classList.add("lit");
        [band.getAttribute("data-from"), band.getAttribute("data-to")].forEach(function (key) {
          if (nodeOf[key]) { nodeOf[key].classList.add("lit"); }
        });
      });
    };
    var dark = function () {
      flow.classList.remove("picking");
      all(".lit", flow).forEach(function (lit) { lit.classList.remove("lit"); });
    };
    bands.forEach(function (band) {
      band.addEventListener("pointerenter", function () { light([band]); });
      band.addEventListener("pointerleave", dark);
    });
    nodes.forEach(function (node) {
      var key = node.getAttribute("data-node");
      node.addEventListener("pointerenter", function () {
        node.classList.add("lit");
        light(bands.filter(function (band) {
          return band.getAttribute("data-from") === key || band.getAttribute("data-to") === key;
        }));
      });
      node.addEventListener("pointerleave", dark);
      // A source or a kind picks its files in the list below.
      var pick = node.hasAttribute("data-kind") ? { kind: node.getAttribute("data-kind") } :
        node.hasAttribute("data-source") ? { source: node.getAttribute("data-source") } : null;
      if (pick && filesApi) {
        node.classList.add("picks");
        node.addEventListener("click", function () { filesApi(pick); });
      }
    });
    if (filesApi) { flow.classList.add("live"); }
  }

  // ---- The links at the top: which section is in view ---------------------

  var links = all(".sections a");
  if (links.length && "IntersectionObserver" in window) {
    var linkOf = {};
    links.forEach(function (link) { linkOf[link.getAttribute("href").slice(1)] = link; });
    var inView = {};
    // The page opens at its first section. Between two sections, the one
    // last in view stays marked.
    links[0].setAttribute("aria-current", "true");
    var mark = function () {
      var current = null;
      links.forEach(function (link) {
        var id = link.getAttribute("href").slice(1);
        if (current === null && inView[id]) { current = id; }
      });
      if (!current) { return; }
      links.forEach(function (link) { link.removeAttribute("aria-current"); });
      linkOf[current].setAttribute("aria-current", "true");
    };
    var watcher = new IntersectionObserver(function (entries) {
      entries.forEach(function (entry) { inView[entry.target.id] = entry.isIntersecting; });
      mark();
    }, { rootMargin: "-25% 0px -60% 0px" });
    Object.keys(linkOf).forEach(function (id) {
      var section = byId(id);
      if (section) { watcher.observe(section); }
    });
  }

  // ---- Paper: open what is folded ----------------------------------------

  var opened = [];
  window.addEventListener("beforeprint", function () {
    opened = all("details.group:not([open]), details.passed:not([open]), details.fold:not([open])");
    opened.forEach(function (fold) { fold.open = true; });
  });
  window.addEventListener("afterprint", function () {
    opened.forEach(function (fold) { fold.open = false; });
    opened = [];
  });
})();
