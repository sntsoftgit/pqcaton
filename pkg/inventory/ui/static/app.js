// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

// 행 추가 · 제거 뒤의 포커스.
//
// 「행 추가」를 누르면 새 행의 첫 칸으로, 「제거」를 누르면 다음 행의 첫 칸으로 포커스를 옮긴다.
// 다음 행이 없거나 그 사이 사라졌으면 그 표의 「행 추가」 버튼으로 간다. 옮기지 않으면 포커스가
// 지워진 버튼과 함께 사라져 키보드로 쓰는 사람은 문서 처음부터 다시 Tab을 눌러야 한다.
//
// 옮길 곳은 바꾸기 직전(htmx:beforeSwap)에 기억하고, 바꾼 뒤(htmx:afterSettle)에 옮긴다. 지워진
// 행과 갈아 끼운 버튼에서 나는 이벤트는 문서까지 올라오지 않으므로, 같은 일을 짧은 시간 뒤에 한
// 번 더 시도한다(먼저 된 쪽만 옮긴다).
//
// 양수 tabindex를 쓰지 않고 :focus-visible을 지우지 않는다. 버튼은 data-focus로 고른다:
// "new"는 행 추가, "next"는 제거다. 파일은 아무것도 바꾸지 않는다.
(function () {
  "use strict";

  var controls = "input:not([type=hidden]), select, textarea, button";
  var pending = null;

  function first(el) {
    return el ? el.querySelector(controls) : null;
  }

  // addButton: 그 행이 속한 표의 「행 추가」 버튼. 자산 표는 노드마다 따로라 가장 가까운 묶음부터 본다.
  function addButton(from) {
    var box = from.closest(".assets") || from.closest("fieldset");
    return box ? box.querySelector(":scope > .addrow button") : null;
  }

  function apply() {
    var p = pending;
    pending = null;
    if (!p) {
      return;
    }
    var to = null;
    if (p.kind === "new") {
      var added = p.last ? p.last.nextElementSibling : p.target.firstElementChild;
      to = first(added);
    } else {
      to = p.next && p.next.isConnected ? p.next : null;
    }
    if (!to || !to.isConnected) {
      to = p.add && p.add.isConnected ? p.add : null;
    }
    if (!to && p.box) {
      to = p.box.querySelector(":scope > .addrow button");
    }
    if (to) {
      to.focus();
    }
  }

  document.addEventListener("htmx:beforeSwap", function (evt) {
    var d = evt.detail;
    var trigger = d.requestConfig && d.requestConfig.elt;
    var kind = trigger && trigger.getAttribute("data-focus");
    if (kind === "new") {
      pending = { kind: kind, target: d.target, last: d.target.lastElementChild,
        box: d.target.closest(".assets") || d.target.closest("fieldset") };
    } else if (kind === "next") {
      var row = d.target;
      pending = { kind: kind, next: first(row.nextElementSibling), add: addButton(row),
        box: row.closest(".assets") || row.closest("fieldset") };
    } else {
      return;
    }
    setTimeout(apply, 150);
  });

  document.addEventListener("htmx:afterSettle", apply);
})();

// 선언 양식: 적다 만 줄과 오류 목록.
//
// 줄에 무엇이든 적었으면 그 줄의 이름과 IP(자산은 컴포넌트, 엣지는 보내는 쪽 · 받는 쪽)가 있어야 한다. 자산 줄의 런타임을
// 기본값에서 바꾼 것도 적은 것으로 본다. 서버가 같은 것을 보고 저장을 거절하므로
// (pkg/inventory/ui/declform.go), 여기서는 보내기 전에 브라우저가 그 칸을 짚게 required만 건다. 기존 줄의 required는
// 서버가 그릴 때 이미 달려 있고 여기서 떼지 않는다. 아무것도 적지 않은 새 줄은 걸지 않는다(서버도 그 줄을 버린다).
//
// 오류 목록의 링크는 그 칸으로 포커스를 옮긴다. 스크립트가 막혀도 링크는 그 칸으로 간다.
(function () {
  "use strict";

  function need(el) {
    var scope = el.closest(el.getAttribute("data-need-scope"));
    if (!scope) {
      return;
    }
    if (el.getAttribute("data-need-kept") === null) {
      el.setAttribute("data-need-kept", el.required ? "1" : "0");
    }
    var filled = el.getAttribute("data-need-kept") === "1";
    var others = scope.querySelectorAll("input[type=text]");
    for (var i = 0; i < others.length; i++) {
      if (others[i] !== el && others[i].value.trim() !== "") {
        filled = true;
      }
    }
    var picked = scope.querySelectorAll("select");
    for (var j = 0; j < picked.length; j++) {
      if (picked[j].selectedIndex > 0) {
        filled = true;
      }
    }
    el.required = filled;
  }

  function needAll() {
    var all = document.querySelectorAll("[data-need-scope]");
    for (var i = 0; i < all.length; i++) {
      need(all[i]);
    }
  }

  document.addEventListener("input", needAll);
  document.addEventListener("change", needAll);
  document.addEventListener("htmx:afterSettle", needAll);
  needAll();

  document.addEventListener("click", function (evt) {
    var a = evt.target.closest ? evt.target.closest("a[data-focus-field]") : null;
    var to = a ? document.getElementById(a.getAttribute("href").slice(1)) : null;
    if (to) {
      evt.preventDefault();
      to.focus();
      to.scrollIntoView({ block: "center" });
    }
  });
})();


// 저장하지 않은 입력을 두고 떠나지 않게 한다(편집 양식: form[data-guard]).
//
// 양식의 처음 모습을 기억해 두고 지금 모습과 견준다. 다르면 버튼 줄에 그 사실을 적고(data-unsaved-text), 화면을 떠나려 할
// 때(단계 카드 · 새로 고침 · 탭 닫기 · 말 바꾸기) 브라우저가 묻게 한다. 묻는 창의 글은 브라우저가 정한다. 그 양식을 보내는
// 중에는 묻지 않는다. 같은 화면의 다른 양식을 보내 떠날 때는 묻는다.
//
// 견줄 때 빈 칸과 기본값 그대로인 선택은 뺀다. 「행 추가」로 연 빈 줄은 입력이 아니다(서버도 그 줄을 버린다). 줄을
// 「제거」한 것과 값을 지운 것은 처음 모습에 있던 것이 빠지므로 달라진 것으로 본다. 저장을 거절한 화면은 서버가
// data-guard="dirty"로 그려, 처음부터 저장하지 않은 입력이 있는 것으로 본다.
//
// 「다시 불러오기」는 양식을 통째로 갈아 끼운다. 새 양식은 그때의 모습이 처음 모습이다.
(function () {
  "use strict";

  var first = new WeakMap();
  var sending = null;

  function shape(form) {
    var out = [];
    var els = form.elements;
    for (var i = 0; i < els.length; i++) {
      var el = els[i];
      // 숨은 칸도 견준다: 자산 스코프 화면의 「제거」 표시(rule.L.I.remove)는 숨은 칸으로만 드러난다. 토큰과 rev는 입력이 아니다.
      if (!el.name || el.disabled || el.type === "submit" || el.type === "button" ||
          (el.type === "hidden" && (el.name === "csrf_token" || el.name === "rev"))) {
        continue;
      }
      if (el.type === "checkbox" || el.type === "radio") {
        if (el.checked) {
          out.push(el.name + "=" + el.value);
        }
      } else if (el.tagName === "SELECT") {
        var opt = el.options[el.selectedIndex];
        var def = 0;
        for (var j = 0; j < el.options.length; j++) {
          if (el.options[j].defaultSelected) {
            def = j;
          }
        }
        if (opt && el.selectedIndex !== def) {
          out.push(el.name + "=" + opt.value);
        }
      } else if (el.value !== "") {
        out.push(el.name + "=" + el.value);
      }
    }
    return out.sort().join("\n");
  }

  function forms() {
    return document.querySelectorAll("form[data-guard]");
  }

  function dirty(form) {
    if (!first.has(form)) {
      first.set(form, shape(form));
    }
    return form.getAttribute("data-guard") === "dirty" || first.get(form) !== shape(form);
  }

  function show() {
    var all = forms();
    for (var i = 0; i < all.length; i++) {
      var is = dirty(all[i]);
      var notes = all[i].querySelectorAll("[data-unsaved-text]");
      for (var j = 0; j < notes.length; j++) {
        var text = is ? notes[j].getAttribute("data-unsaved-text") : "";
        if (notes[j].textContent !== text) {
          notes[j].textContent = text;
        }
      }
    }
  }

  document.addEventListener("input", show);
  document.addEventListener("change", show);
  document.addEventListener("htmx:afterSettle", show);
  document.addEventListener("submit", function (evt) {
    sending = evt.target;
  });
  window.addEventListener("beforeunload", function (evt) {
    var all = forms();
    for (var i = 0; i < all.length; i++) {
      if (all[i] !== sending && dirty(all[i])) {
        evt.preventDefault();
        evt.returnValue = "";
        sending = null;
        return;
      }
    }
  });
  show();
})();

// 03 판정: 활성화 훅은 위임 수준이 L3일 때만 펼친다.
//
// 수준을 고르는 선택(select[data-level])이 바뀌면 그 항목의 훅 줄(data-l3-for)을 펴거나 접는다. **칸을 없애지 않고
// hidden만 바꾼다**: L3에서 적고 다른 수준으로 갔다가 돌아오면 적은 값이 그대로 있다. 접힌 채로 값이 있으면 그 사실을
// 알리는 줄(data-l3-kept-for)을 보인다. 처음 모습은 서버가 같은 규칙으로 그린다(review.templ의 hooksRow).
(function () {
  "use strict";

  function rowsFor(sel, attr) {
    var out = [];
    var rows = sel.form ? sel.form.querySelectorAll("[" + attr + "]") : [];
    for (var i = 0; i < rows.length; i++) {
      if (rows[i].getAttribute(attr) === sel.name) {
        out.push(rows[i]);
      }
    }
    return out;
  }

  function sync(sel) {
    var l3 = sel.value === "L3";
    var filled = false;
    var hooks = rowsFor(sel, "data-l3-for");
    for (var i = 0; i < hooks.length; i++) {
      hooks[i].hidden = !l3;
      var ins = hooks[i].querySelectorAll("input[type=text]");
      for (var j = 0; j < ins.length; j++) {
        if (ins[j].value.trim() !== "") {
          filled = true;
        }
      }
    }
    var kept = rowsFor(sel, "data-l3-kept-for");
    for (var k = 0; k < kept.length; k++) {
      kept[k].hidden = l3 || !filled;
    }
  }

  document.addEventListener("change", function (evt) {
    if (evt.target.matches && evt.target.matches("select[data-level]")) {
      sync(evt.target);
    }
  });
  var all = document.querySelectorAll("select[data-level]");
  for (var i = 0; i < all.length; i++) {
    sync(all[i]);
  }
})();

// 다시 받는 조각 안의 펼침 상태를 지킨다(01의 상세 로그).
//
// 관측이 도는 동안 실행 상태 조각은 2초마다 통째로 갈린다. 그대로 두면 펼쳐 둔 상세 로그가 그때마다 접힌다. 갈기 전에
// 펼쳐져 있던 것(details[data-keep-open])을 기억했다가 간 뒤에 다시 편다. 사람이 접으면 접힌 채로 둔다.
(function () {
  "use strict";

  var open = {};

  document.addEventListener("toggle", function (evt) {
    var key = evt.target.getAttribute && evt.target.getAttribute("data-keep-open");
    if (key) {
      open[key] = evt.target.open;
    }
  }, true);

  document.addEventListener("htmx:afterSettle", function () {
    var all = document.querySelectorAll("details[data-keep-open]");
    for (var i = 0; i < all.length; i++) {
      if (open[all[i].getAttribute("data-keep-open")]) {
        all[i].open = true;
      }
    }
  });
})();

// 화면의 도움말을 한꺼번에 여닫는 단추(상단의 [data-help-all]).
//
// 대상은 개념 · 배경 설명(details[data-help])뿐이다. 상세 로그, 접어 둔 적재 구역, 「해결 방법」은 건드리지 않는다.
// 하나라도 닫혀 있으면 모두 열고, 모두 열려 있으면 닫는다. 단추는 스크립트가 돌 때만 보인다(서버는 hidden으로 그린다).
(function () {
  "use strict";

  var button = document.querySelector("[data-help-all]");
  if (!button) {
    return;
  }

  function helps() {
    return document.querySelectorAll("details[data-help]");
  }

  function allOpen(list) {
    for (var i = 0; i < list.length; i++) {
      if (!list[i].open) {
        return false;
      }
    }
    return list.length > 0;
  }

  function sync() {
    var list = helps();
    var open = allOpen(list);
    button.hidden = list.length === 0;
    button.textContent = button.getAttribute(open ? "data-close-text" : "data-open-text");
    button.setAttribute("aria-expanded", open ? "true" : "false");
  }

  button.addEventListener("click", function () {
    var list = helps();
    var open = !allOpen(list);
    for (var i = 0; i < list.length; i++) {
      list[i].open = open;
    }
    sync();
  });

  document.addEventListener("toggle", function (evt) {
    if (evt.target.hasAttribute && evt.target.hasAttribute("data-help")) {
      sync();
    }
  }, true);
  document.addEventListener("htmx:afterSettle", sync);
  sync();
})();

// data-confirm: 되돌릴 수 없는 일을 하는 단추. 누르면 그 글로 확인을 받고, 아니라고 하면 아무 일도 하지 않는다.
(function () {
  document.addEventListener("click", function (evt) {
    var el = evt.target && evt.target.closest ? evt.target.closest("[data-confirm]") : null;
    if (el && !window.confirm(el.getAttribute("data-confirm"))) {
      evt.preventDefault();
      evt.stopPropagation();
    }
  }, true);
})();
