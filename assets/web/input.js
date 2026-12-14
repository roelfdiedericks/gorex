// The input of a program to a scripted browser pane (web_scripted.go):
// its mouse, wheel, key and text events, made in the page
// as DOM events at CSS pixels of the viewport, with what a browser does
// for them by default: focus, clicks, scrolling and typing. Pages that
// look at isTrusted ignore them.
(function (events) {
	const st = window.__gorexInput || (window.__gorexInput = { buttons: 0, down: null, over: null });
	const bits = { left: 1, right: 2, middle: 4 };
	const numbers = { left: 0, middle: 1, right: 2 };
	const keysOf = (mods) => {
		const m = (mods || []).map((s) => String(s).toLowerCase());
		const has = (...names) => names.some((n) => m.includes(n));
		return { altKey: has("alt", "option"), ctrlKey: has("ctrl", "control"), metaKey: has("meta", "cmd", "command"), shiftKey: has("shift") };
	};
	const deep = (el) => {
		while (el && el.shadowRoot && el.shadowRoot.activeElement) el = el.shadowRoot.activeElement;
		return el;
	};
	const at = (x, y) => {
		let el = document.elementFromPoint(x, y);
		while (el && el.shadowRoot) {
			const inner = el.shadowRoot.elementFromPoint(x, y);
			if (!inner || inner === el) break;
			el = inner;
		}
		return el || document.documentElement;
	};
	const editable = (el) => {
		if (!el) return false;
		if (el.isContentEditable) return true;
		if (el.localName === "textarea") return !el.readOnly && !el.disabled;
		if (el.localName !== "input") return false;
		const t = (el.type || "text").toLowerCase();
		return !el.readOnly && !el.disabled && ["text", "search", "url", "tel", "email", "password", "number", ""].includes(t);
	};
	const focusable = "input,textarea,select,button,a[href],area[href],iframe,summary,[tabindex],[contenteditable=''],[contenteditable='true']";
	const focusTarget = (el) => (el && el.closest ? el.closest(focusable) : null);
	const send = (el, type, Kind, init) => el.dispatchEvent(new Kind(type, Object.assign({ bubbles: true, cancelable: true, composed: true, view: window }, init)));
	const common = (a, b) => {
		for (let n = a; n; n = n.parentNode) if (n.contains && n.contains(b)) return n;
		return null;
	};
	const insert = (el, text) => {
		if (!editable(el)) return;
		el.focus();
		if (document.execCommand("insertText", false, text)) return;
		if (el.isContentEditable) return;
		const s = el.selectionStart ?? el.value.length, e = el.selectionEnd ?? el.value.length;
		el.setRangeText(text, s, e, "end");
		el.dispatchEvent(new InputEvent("input", { bubbles: true, composed: true, inputType: "insertText", data: text }));
	};
	const erase = (el, forward) => {
		if (!editable(el)) return;
		el.focus();
		if (document.execCommand(forward ? "forwardDelete" : "delete", false)) return;
		if (el.isContentEditable) return;
		let s = el.selectionStart ?? el.value.length, e = el.selectionEnd ?? el.value.length;
		if (s === e) {
			if (forward) e = Math.min(el.value.length, e + 1);
			else s = Math.max(0, s - 1);
		}
		el.setRangeText("", s, e, "end");
		el.dispatchEvent(new InputEvent("input", { bubbles: true, composed: true, inputType: forward ? "deleteContentForward" : "deleteContentBackward" }));
	};
	const scroller = (el) => {
		for (let n = el; n && n !== document.documentElement && n !== document.body; n = n.parentElement) {
			const s = getComputedStyle(n);
			if (/(auto|scroll|overlay)/.test(s.overflowY + s.overflowX) && (n.scrollHeight > n.clientHeight || n.scrollWidth > n.clientWidth)) return n;
		}
		return null;
	};
	const scrollBy = (el, dx, dy) => {
		const n = scroller(el);
		if (n) n.scrollBy({ left: dx, top: dy, behavior: "instant" });
		else window.scrollBy({ left: dx, top: dy, behavior: "instant" });
	};
	const tab = (back) => {
		const all = Array.from(document.querySelectorAll(focusable)).filter((el) => !el.disabled && el.tabIndex >= 0 && el.getClientRects().length > 0);
		if (!all.length) return;
		const i = all.indexOf(deep(document.activeElement));
		const next = all[(i < 0 ? (back ? all.length - 1 : 0) : i + (back ? all.length - 1 : 1)) % all.length];
		next.focus();
	};
	const key = (e, mods, down) => {
		const target = deep(document.activeElement) || document.body || document.documentElement;
		const init = Object.assign({ key: e.key || "", code: e.code || "", repeat: false }, mods);
		if (!down) {
			send(target, "keyup", KeyboardEvent, init);
			return;
		}
		if (!send(target, "keydown", KeyboardEvent, init)) return;
		const shortcut = mods.ctrlKey || mods.altKey || mods.metaKey;
		let text = e.text || "";
		if (!text && !shortcut && [...(e.key || "")].length === 1) text = e.key;
		if (text && !shortcut && e.key !== "Enter") {
			send(target, "keypress", KeyboardEvent, init);
			if (target.localName === "button" || (target.localName === "input" && ["checkbox", "radio", "button", "submit", "reset"].includes(target.type))) {
				if (text === " ") target.click();
				return;
			}
			if (editable(target)) insert(target, text);
			else if (text === " ") scrollBy(target, 0, mods.shiftKey ? -innerHeight * 0.85 : innerHeight * 0.85);
			return;
		}
		switch (e.key) {
			case "Enter":
				send(target, "keypress", KeyboardEvent, init);
				if (target.localName === "textarea" || target.isContentEditable) insert(target, "\n");
				else if (target.localName === "input" && target.form) {
					const submit = target.form.querySelector("[type=submit],button:not([type])");
					if (submit) submit.click();
					else target.form.requestSubmit();
				} else if (target.localName === "a" || target.localName === "button" || target.getAttribute("role") === "button") target.click();
				return;
			case "Backspace":
				erase(target, false);
				return;
			case "Delete":
				erase(target, true);
				return;
			case "Tab":
				tab(mods.shiftKey);
				return;
			case "ArrowDown":
			case "ArrowUp":
			case "ArrowLeft":
			case "ArrowRight":
				if (editable(target)) {
					if (target.setSelectionRange && (e.key === "ArrowLeft" || e.key === "ArrowRight")) {
						const p = Math.max(0, Math.min(target.value.length, (target.selectionStart ?? 0) + (e.key === "ArrowLeft" ? -1 : 1)));
						target.setSelectionRange(p, p);
					}
					return;
				}
				scrollBy(target, e.key === "ArrowLeft" ? -40 : e.key === "ArrowRight" ? 40 : 0, e.key === "ArrowUp" ? -40 : e.key === "ArrowDown" ? 40 : 0);
				return;
			case "PageDown":
			case "PageUp":
				if (!editable(target)) scrollBy(target, 0, (e.key === "PageUp" ? -1 : 1) * innerHeight * 0.85);
				return;
			case "Home":
			case "End":
				if (!editable(target)) window.scrollTo({ top: e.key === "Home" ? 0 : document.documentElement.scrollHeight, behavior: "instant" });
				return;
		}
		if (shortcut && (mods.ctrlKey || mods.metaKey)) {
			const k = (e.key || "").toLowerCase();
			const command = { a: "selectAll", c: "copy", x: "cut", v: "paste", z: mods.shiftKey ? "redo" : "undo", y: "redo" }[k];
			if (command) document.execCommand(command, false);
		}
	};
	for (const e of events) {
		const mods = keysOf(e.mods);
		switch (e.type) {
			case "mouse": {
				const x = Number(e.x) || 0, y = Number(e.y) || 0;
				const el = at(x, y);
				const name = e.button || "left";
				const button = numbers[name] ?? 0;
				const clicks = e.clicks === undefined || e.clicks === null ? (e.action === "move" ? 0 : 1) : Math.max(0, Math.min(16, e.clicks));
				const base = () => Object.assign({ clientX: x, clientY: y, screenX: x, screenY: y, button, buttons: st.buttons, detail: clicks }, mods);
				const pointer = () => Object.assign(base(), { pointerId: 1, pointerType: "mouse", isPrimary: true, pressure: st.buttons ? 0.5 : 0 });
				if (e.action === "move") {
					if (st.over !== el) {
						if (st.over && st.over.isConnected) {
							send(st.over, "pointerout", PointerEvent, Object.assign(pointer(), { relatedTarget: el }));
							send(st.over, "mouseout", MouseEvent, Object.assign(base(), { relatedTarget: el }));
						}
						send(el, "pointerover", PointerEvent, Object.assign(pointer(), { relatedTarget: st.over }));
						send(el, "mouseover", MouseEvent, Object.assign(base(), { relatedTarget: st.over }));
						st.over = el;
					}
					send(el, "pointermove", PointerEvent, pointer());
					send(el, "mousemove", MouseEvent, base());
				} else if (e.action === "down") {
					st.buttons |= bits[name] || 1;
					send(el, "pointerdown", PointerEvent, pointer());
					if (send(el, "mousedown", MouseEvent, base()) && button === 0) {
						const f = focusTarget(el);
						if (f) f.focus();
						else if (document.activeElement && document.activeElement.blur) document.activeElement.blur();
					}
					st.down = el;
				} else if (e.action === "up") {
					st.buttons &= ~(bits[name] || 1);
					send(el, "pointerup", PointerEvent, pointer());
					send(el, "mouseup", MouseEvent, base());
					const target = st.down ? common(st.down, el) : el;
					st.down = null;
					if (target && button === 0 && clicks > 0) {
						send(target, "click", MouseEvent, base());
						if (clicks === 2) send(target, "dblclick", MouseEvent, base());
					} else if (target && button === 2) {
						send(target, "contextmenu", MouseEvent, base());
					} else if (target && button === 1) {
						send(target, "auxclick", MouseEvent, base());
					}
				} else {
					throw new Error("a mouse event's action is move, down or up");
				}
				break;
			}
			case "wheel": {
				const x = Number(e.x) || 0, y = Number(e.y) || 0;
				const el = at(x, y);
				if (send(el, "wheel", WheelEvent, Object.assign({ clientX: x, clientY: y, deltaX: Number(e.dx) || 0, deltaY: Number(e.dy) || 0, deltaMode: 0 }, mods))) {
					scrollBy(el, Number(e.dx) || 0, Number(e.dy) || 0);
				}
				break;
			}
			case "key":
				if (e.action !== "down" && e.action !== "up") throw new Error("a key event's action is down or up");
				key(e, mods, e.action === "down");
				break;
			case "text":
				insert(deep(document.activeElement), String(e.text || ""));
				break;
			default:
				throw new Error("an input event is mouse, wheel, key or text");
		}
	}
})
