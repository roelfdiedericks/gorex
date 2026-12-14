// GoRex's script in every document of a scripted browser pane
// (web_scripted.go), before the page's own scripts. It keeps what the page
// tells the program in a queue that GoRex takes with Page.Eval: the
// messages omp's scripts post to WebKit's message handlers, the page's
// own changes of address, and the dialogs it answered for the program.
(() => {
	if (window.__gorexPage) return;
	const queue = [];
	const max = 2000;
	let dropped = 0;
	const push = (item) => {
		queue.push(item);
		if (queue.length > max) {
			queue.splice(0, queue.length - max);
			dropped++;
		}
	};
	const plain = {
		// policy is how dialogs are answered: "" shows them to the user,
		// else "default", "accept" or "dismiss", which GoRex sets.
		policy: "",
		ran: false,
		take() {
			const items = queue.splice(0, queue.length);
			if (dropped) {
				items.unshift({ h: "dropped", n: dropped });
				dropped = 0;
			}
			return items;
		},
	};
	Object.defineProperty(window, "__gorexPage", { value: plain, configurable: false, enumerable: false, writable: false });

	// WebKit's message handlers, which omp's scripts post to as in Tern.
	// Where the engine has its own (WKWebView, WebKitGTK), window.webkit is
	// read-only, and GoRex's handlers go on its handler object, beside the
	// engine's; elsewhere GoRex makes window.webkit.
	const handler = (h) => Object.freeze({ postMessage(body) { push({ h, b: typeof body === "string" ? body : JSON.stringify(body) }); } });
	const old = window.webkit && window.webkit.messageHandlers;
	try {
		if (old && !old.stencil) {
			for (const h of ["stencil", "stencilFrame"]) {
				Object.defineProperty(old, h, { value: handler(h), configurable: true });
			}
		} else if (!old) {
			const handlers = Object.freeze({ stencil: handler("stencil"), stencilFrame: handler("stencilFrame") });
			Object.defineProperty(window, "webkit", { value: Object.freeze({ messageHandlers: handlers }), configurable: true });
		}
	} catch (e) {}

	// The address the page changes itself, which no load tells.
	let last = location.href;
	const moved = () => {
		if (location.href !== last) {
			last = location.href;
			push({ h: "url", url: last });
		}
	};
	for (const name of ["pushState", "replaceState"]) {
		const real = history[name];
		history[name] = function () {
			const r = real.apply(this, arguments);
			moved();
			return r;
		};
	}
	window.addEventListener("popstate", moved);
	window.addEventListener("hashchange", moved);

	// Dialogs the program answers by its policy. A page can't be held
	// while it waits, so the default policy accepts an alert and dismisses
	// a confirm or a prompt at once, and says so.
	const real = { alert: window.alert, confirm: window.confirm, prompt: window.prompt };
	const answer = (kind, message, def) => {
		const policy = plain.policy;
		if (!policy) return null;
		const accept = policy === "accept" || (policy === "default" && kind === "alert");
		push({ h: "dialog", kind, message: String(message === undefined ? "" : message), default: def, handled: accept ? "accepted" : "dismissed" });
		return accept;
	};
	window.alert = function alert(message) {
		if (answer("alert", message, "") === null) return real.alert.apply(window, arguments);
	};
	window.confirm = function confirm(message) {
		const accept = answer("confirm", message, "");
		return accept === null ? real.confirm.apply(window, arguments) : accept;
	};
	window.prompt = function prompt(message, value) {
		const def = value === undefined || value === null ? "" : String(value);
		const accept = answer("prompt", message, def);
		return accept === null ? real.prompt.apply(window, arguments) : accept ? def : null;
	};
})();
