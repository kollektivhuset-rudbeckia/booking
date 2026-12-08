// Small progressive enhancements. The site works without any of this.
(function () {
	'use strict';

	// --- Theme toggle -------------------------------------------------------
	var root = document.documentElement;
	var stored = null;
	try { stored = localStorage.getItem('rb-theme'); } catch (e) { /* private mode */ }
	if (stored === 'light' || stored === 'dark') {
		root.setAttribute('data-theme', stored);
	}
	var toggle = document.querySelector('[data-theme-toggle]');
	if (toggle) {
		toggle.addEventListener('click', function () {
			var dark = root.getAttribute('data-theme') === 'dark' ||
				(root.getAttribute('data-theme') !== 'light' &&
					window.matchMedia('(prefers-color-scheme: dark)').matches);
			var next = dark ? 'light' : 'dark';
			root.setAttribute('data-theme', next);
			try { localStorage.setItem('rb-theme', next); } catch (e) { /* ignore */ }
		});
	}

	// --- Staying put when a filter reloads the page ----------------------------
	// Changing a filter reloads the page, which would otherwise jump back to
	// the top every time something more is ticked or a colour key is clicked.
	// Forms and link lists marked data-keep-scroll remember where the reader
	// was, and the next page on the same address scrolls back there.
	var scrollKey = 'rb-keep-scroll';
	function keepScroll() {
		try {
			sessionStorage.setItem(scrollKey, JSON.stringify({ path: location.pathname, y: window.scrollY }));
		} catch (e) { /* private mode */ }
	}
	try {
		var kept = JSON.parse(sessionStorage.getItem(scrollKey) || 'null');
		sessionStorage.removeItem(scrollKey);
		if (kept && kept.path === location.pathname) {
			if ('scrollRestoration' in history) { history.scrollRestoration = 'manual'; }
			window.scrollTo(0, kept.y);
		}
	} catch (e) { /* ignore */ }
	document.querySelectorAll('form[data-keep-scroll]').forEach(function (form) {
		form.addEventListener('submit', keepScroll);
	});
	document.querySelectorAll('[data-keep-scroll] a[href]').forEach(function (link) {
		link.addEventListener('click', keepScroll);
	});

	// --- Filters that apply themselves ---------------------------------------
	// Choosing in a select is the whole decision, so the form goes straight
	// away and its button, which is there for when this script is not, hides.
	document.querySelectorAll('form[data-autosubmit]').forEach(function (form) {
		form.querySelectorAll('select').forEach(function (select) {
			select.addEventListener('change', function () {
				if (form.hasAttribute('data-keep-scroll')) { keepScroll(); }
				form.submit();
			});
		});
		form.querySelectorAll('[data-autosubmit-hide]').forEach(function (button) {
			button.hidden = true;
		});
	});

	// --- A list to tick several things in -----------------------------------
	// Ticking does not reload the page on every click, or nobody could tick
	// two. The choice is shown when the list is closed again, or with its
	// own button.
	document.querySelectorAll('details[data-multi-pick]').forEach(function (pick) {
		var form = pick.closest('form');
		var changed = false;
		pick.addEventListener('change', function () { changed = true; });
		pick.addEventListener('toggle', function () {
			if (!pick.open && changed && form) {
				if (form.hasAttribute('data-keep-scroll')) { keepScroll(); }
				form.submit();
			}
		});
		// A click anywhere else closes it, the way a menu would.
		document.addEventListener('click', function (event) {
			if (pick.open && !pick.contains(event.target)) { pick.open = false; }
		});
		pick.addEventListener('keydown', function (event) {
			if (event.key === 'Escape' && pick.open) {
				pick.open = false;
				pick.querySelector('summary').focus();
			}
		});
	});

	// --- Booking from the calendar -------------------------------------------
	// A click on a day means "book something here". When the page carries a
	// chooser, it opens on the spot for that day; when it does not, there is
	// only one thing to book and the link already leads straight to it.
	var chooser = document.getElementById('cal-new');
	if (chooser && typeof chooser.showModal === 'function') {
		document.querySelectorAll('a.bigcal-add').forEach(function (add) {
			add.addEventListener('click', function (event) {
				if (event.metaKey || event.ctrlKey || event.shiftKey) { return; }
				event.preventDefault();
				var date = add.getAttribute('data-date');
				var label = chooser.querySelector('[data-pick-label]');
				if (label) { label.textContent = add.getAttribute('data-label'); }
				chooser.querySelectorAll('a[data-pick]').forEach(function (pick) {
					pick.setAttribute('href', '/kalender/ny?datum=' + encodeURIComponent(date) +
						'&typ=' + encodeURIComponent(pick.getAttribute('data-pick')));
				});
				chooser.showModal();
			});
		});
		// A click on the dimmed page around the chooser closes it.
		chooser.addEventListener('click', function (event) {
			if (event.target === chooser) { chooser.close(); }
		});
	}

	// --- Guide pictures open on top of the guide -----------------------------
	// Every picture in the guide is one stop in the same viewer, so the arrows
	// walk through the whole guide rather than one step's pictures.
	var lightbox = document.getElementById('lightbox');
	var pictures = Array.prototype.slice.call(document.querySelectorAll('a[data-lightbox]'));
	if (lightbox && pictures.length && typeof lightbox.showModal === 'function') {
		var shown = 0;
		var image = lightbox.querySelector('[data-lightbox-image]');
		var caption = lightbox.querySelector('[data-lightbox-caption]');
		var counter = lightbox.querySelector('[data-lightbox-count]');
		var steps = lightbox.querySelectorAll('[data-lightbox-step]');
		var show = function (index) {
			shown = (index + pictures.length) % pictures.length;
			var link = pictures[shown];
			var thumb = link.querySelector('img');
			image.src = link.getAttribute('href');
			image.alt = thumb ? thumb.alt : '';
			caption.textContent = image.alt;
			counter.textContent = pictures.length > 1 ? (shown + 1) + ' / ' + pictures.length : '';
		};
		pictures.forEach(function (link, index) {
			link.addEventListener('click', function (event) {
				if (event.metaKey || event.ctrlKey || event.shiftKey) { return; }
				event.preventDefault();
				show(index);
				lightbox.showModal();
			});
		});
		steps.forEach(function (button) {
			button.hidden = pictures.length < 2;
			button.addEventListener('click', function () {
				show(shown + Number(button.getAttribute('data-lightbox-step')));
			});
		});
		lightbox.addEventListener('keydown', function (event) {
			if (event.key === 'ArrowLeft') { show(shown - 1); }
			if (event.key === 'ArrowRight') { show(shown + 1); }
		});
		// A click beside the picture closes it, as does Escape by itself.
		lightbox.addEventListener('click', function (event) {
			if (event.target === lightbox) { lightbox.close(); }
		});
		// Hand the focus back to the picture that was opened last.
		lightbox.addEventListener('close', function () { pictures[shown].focus(); });
	}

	// --- Confirm before destructive submits ---------------------------------
	document.querySelectorAll('form[data-confirm]').forEach(function (form) {
		form.addEventListener('submit', function (event) {
			if (!window.confirm(form.getAttribute('data-confirm'))) {
				event.preventDefault();
			}
		});
	});

	// --- The admin's resource form: only the chosen mode's rules ------------
	// Without this both sets of fields are shown, and the server keeps only
	// the ones that belong to the chosen mode.
	var modePicks = document.querySelectorAll('[data-mode-pick]');
	if (modePicks.length) {
		var showMode = function () {
			var chosen = document.querySelector('[data-mode-pick]:checked');
			document.querySelectorAll('.mode-fields[data-mode]').forEach(function (box) {
				box.hidden = !chosen || box.getAttribute('data-mode') !== chosen.value;
			});
		};
		modePicks.forEach(function (input) { input.addEventListener('change', showMode); });
		showMode();
	}

	// --- Open or close every section of an admin form at once ---------------
	var foldAll = document.querySelector('[data-fold-all]');
	if (foldAll) {
		foldAll.addEventListener('click', function () {
			var folds = document.querySelectorAll('details.fold:not(.danger-zone)');
			var anyClosed = Array.prototype.some.call(folds, function (d) { return !d.open; });
			folds.forEach(function (d) { d.open = anyClosed; });
		});
	}

	// --- Pictures into a Markdown text: drop, paste or pick -----------------
	// Each picture goes up on its own. While it does, a placeholder stands
	// where it will go, so typing can carry on; when it is up, the placeholder
	// becomes the picture's Markdown. Like a comment on a pull request.
	document.querySelectorAll('[data-upload-area]').forEach(function (area) {
		var text = area.querySelector('[data-upload-target]');
		var pick = area.querySelector('[data-upload-pick]');
		if (!text || !window.fetch || !window.FormData) { return; }
		var uploading = text.getAttribute('data-uploading') || 'Uploading';
		var failed = text.getAttribute('data-upload-failed') || 'Upload failed';
		var counter = 0;

		var insert = function (snippet) {
			var start = text.selectionStart, end = text.selectionEnd, value = text.value;
			var before = value.slice(0, start), after = value.slice(end);
			// A picture sits on a line of its own.
			if (before && !/\n$/.test(before)) { snippet = '\n' + snippet; }
			if (!/^\n/.test(after)) { snippet = snippet + '\n'; }
			text.value = before + snippet + after;
			var at = before.length + snippet.length;
			text.setSelectionRange(at, at);
			text.dispatchEvent(new Event('input', { bubbles: true }));
		};
		var replace = function (from, to) {
			var i = text.value.indexOf(from);
			if (i < 0) { return; }
			text.value = text.value.slice(0, i) + to + text.value.slice(i + from.length);
			text.dispatchEvent(new Event('input', { bubbles: true }));
		};
		var upload = function (file) {
			if (!/^image\//.test(file.type)) { return; }
			counter += 1;
			var placeholder = '![' + uploading + ' ' + file.name + ' #' + counter + '…]()';
			insert(placeholder);
			area.classList.add('is-uploading');
			var body = new FormData();
			body.append('file', file, file.name);
			fetch('/admin/bilder', { method: 'POST', body: body, credentials: 'same-origin' })
				.then(function (res) { return res.json().then(function (data) { return { ok: res.ok, data: data }; }); })
				.then(function (r) {
					if (!r.ok || !r.data.markdown) { throw new Error(r.data.error || failed); }
					replace(placeholder, r.data.markdown);
				})
				.catch(function (err) {
					replace(placeholder + '\n', '');
					replace(placeholder, '');
					window.alert(file.name + ': ' + (err && err.message ? err.message : failed));
				})
				.then(function () {
					if (text.value.indexOf('![' + uploading) < 0) { area.classList.remove('is-uploading'); }
				});
		};
		var uploadAll = function (files) {
			Array.prototype.forEach.call(files || [], upload);
		};

		var depth = 0;
		area.addEventListener('dragenter', function (e) {
			if (e.dataTransfer && Array.prototype.indexOf.call(e.dataTransfer.types, 'Files') >= 0) {
				depth += 1; area.classList.add('is-dragging');
			}
		});
		area.addEventListener('dragleave', function () {
			depth = Math.max(0, depth - 1);
			if (!depth) { area.classList.remove('is-dragging'); }
		});
		area.addEventListener('dragover', function (e) {
			if (e.dataTransfer && Array.prototype.indexOf.call(e.dataTransfer.types, 'Files') >= 0) { e.preventDefault(); }
		});
		area.addEventListener('drop', function (e) {
			depth = 0; area.classList.remove('is-dragging');
			if (!e.dataTransfer || !e.dataTransfer.files.length) { return; }
			e.preventDefault();
			text.focus();
			uploadAll(e.dataTransfer.files);
		});
		text.addEventListener('paste', function (e) {
			var files = e.clipboardData && e.clipboardData.files;
			if (files && files.length) { e.preventDefault(); uploadAll(files); }
		});
		if (pick) {
			pick.addEventListener('change', function () { uploadAll(pick.files); pick.value = ''; });
		}
	});

	// --- Keep the chosen day in view ----------------------------------------
	var selected = document.querySelector('.daytab.is-selected');
	if (selected && selected.scrollIntoView) {
		selected.scrollIntoView({ block: 'nearest', inline: 'center' });
	}

	// --- Live slot list while typing an own length ---------------------------
	// The page works without this: the form submits normally and the server
	// renders the same result. This only saves the trip.
	var lengthForm = document.querySelector('form[data-live-duration]');
	var slotArea = document.getElementById('slot-area');
	var feedback = document.getElementById('custom-feedback');

	if (lengthForm && slotArea && feedback && window.fetch && window.AbortController) {
		var input = lengthForm.querySelector('input[name="langd"]');
		var submit = lengthForm.querySelector('button[type="submit"]');
		var pending = null;
		var timer = null;
		var latest = 0;

		// Pressing Enter still submits, so the button is redundant now.
		if (submit) { submit.hidden = true; }

		var apply = function (html, url) {
			var doc = new DOMParser().parseFromString(html, 'text/html');
			var nextFeedback = doc.getElementById('custom-feedback');
			var nextSlots = doc.getElementById('slot-area');
			if (!nextFeedback || !nextSlots) { return; }

			feedback.innerHTML = nextFeedback.innerHTML;

			// A rejected length leaves the times alone rather than snapping
			// them back to a default, which would jump around mid-typing.
			if (!nextFeedback.querySelector('.alert')) {
				slotArea.innerHTML = nextSlots.innerHTML;
				var track = document.getElementById('timeline-track');
				var nextTrack = doc.getElementById('timeline-track');
				if (track && nextTrack) { track.innerHTML = nextTrack.innerHTML; }
				history.replaceState(null, '', url);
			}
		};

		var update = function () {
			if (!input.value.trim()) { return; }

			var url = lengthForm.getAttribute('action') + '?' +
				new URLSearchParams(new FormData(lengthForm)).toString();

			if (pending) { pending.abort(); }
			pending = new AbortController();

			var mine = ++latest;
			slotArea.setAttribute('aria-busy', 'true');
			slotArea.classList.add('is-loading');

			fetch(url, { signal: pending.signal, headers: { 'Accept': 'text/html' } })
				.then(function (response) {
					if (!response.ok) { throw new Error('status ' + response.status); }
					return response.text();
				})
				.then(function (html) {
					// A slower earlier request must not overwrite a newer one.
					if (mine !== latest) { return; }
					apply(html, url);
				})
				.catch(function (err) {
					if (err.name === 'AbortError') { return; }
					// Give the button back so the member is never stuck.
					if (submit) { submit.hidden = false; }
				})
				.finally(function () {
					if (mine !== latest) { return; }
					slotArea.removeAttribute('aria-busy');
					slotArea.classList.remove('is-loading');
				});
		};

		input.addEventListener('input', function () {
			clearTimeout(timer);
			timer = setTimeout(update, 350);
		});
		// Enter should act immediately rather than wait out the debounce.
		lengthForm.addEventListener('submit', function (event) {
			event.preventDefault();
			clearTimeout(timer);
			update();
		});
	}

	// --- Mattermost user picker ---------------------------------------------
	// The field is a plain text input that submits a username. This turns it
	// into a combobox: the whole list of people who may book is fetched once,
	// indexed by members.js, and searched as you type — by full name or by
	// username, whichever you happen to know. Without JavaScript, or without a
	// chat server, typing the username by hand does exactly the same thing.
	document.querySelectorAll('input[data-member-search]').forEach(function (field) {
		var list = document.getElementById(field.getAttribute('aria-controls'));
		if (!list || !window.fetch || !window.RBMembers) { return; }

		var nameSelector = field.getAttribute('data-member-name');
		var nameField = nameSelector ? document.querySelector(nameSelector) : null;
		var index = null;      // the searchable directory, once fetched
		var remote = false;    // too many members to hold: let the server search
		var loading = null;    // the fetch in flight, so it happens once
		var shown = [];        // what the list currently offers
		var active = -1;       // which option the keyboard is on
		var wait = null;
		var inflight = null;

		var close = function () {
			list.hidden = true;
			list.innerHTML = '';
			field.setAttribute('aria-expanded', 'false');
			field.removeAttribute('aria-activedescendant');
			shown = [];
			active = -1;
		};

		var highlight = function (next) {
			var options = list.children;
			if (!options.length) { return; }
			if (active >= 0 && options[active]) {
				options[active].removeAttribute('aria-selected');
			}
			active = (next + options.length) % options.length;
			options[active].setAttribute('aria-selected', 'true');
			field.setAttribute('aria-activedescendant', options[active].id);
			if (options[active].scrollIntoView) {
				options[active].scrollIntoView({ block: 'nearest' });
			}
		};

		var choose = function (user) {
			if (!user) { return; }
			// The form submits the username, so that is what the field holds.
			field.value = user.username;
			if (nameField && !nameField.value.trim()) {
				nameField.value = user.name || '';
			}
			close();
		};

		var render = function (users) {
			shown = users;
			list.innerHTML = '';
			if (!users.length) {
				close();
				return;
			}
			users.forEach(function (user, i) {
				var option = document.createElement('li');
				option.id = list.id + '-' + i;
				option.className = 'combo-option';
				option.setAttribute('role', 'option');
				var name = document.createElement('strong');
				name.textContent = user.name || user.username;
				var handle = document.createElement('span');
				handle.textContent = '@' + user.username;
				option.appendChild(name);
				option.appendChild(handle);
				// mousedown, not click: the field blurs before a click lands.
				option.addEventListener('mousedown', function (event) {
					event.preventDefault();
					choose(user);
				});
				list.appendChild(option);
			});
			list.hidden = false;
			field.setAttribute('aria-expanded', 'true');
			active = -1;
		};

		// ask lets the server search, for a house too large to send at once.
		var ask = function (term) {
			if (inflight) { inflight.abort(); }
			inflight = window.AbortController ? new AbortController() : null;
			fetch('/medlemmar?q=' + encodeURIComponent(term),
				{ signal: inflight ? inflight.signal : undefined, headers: { 'Accept': 'application/json' } })
				.then(function (response) {
					if (!response.ok) { throw new Error('status ' + response.status); }
					return response.json();
				})
				.then(function (data) { render(data.users || []); })
				.catch(function () { /* the field still works as plain text */ });
		};

		// load fetches the directory once, and remembers if it was too big.
		var load = function () {
			if (loading) { return loading; }
			loading = fetch('/medlemmar', { headers: { 'Accept': 'application/json' } })
				.then(function (response) {
					if (!response.ok) { throw new Error('status ' + response.status); }
					return response.json();
				})
				.then(function (data) {
					remote = !!data.truncated;
					index = window.RBMembers.buildIndex(data.users || []);
				})
				.catch(function () { index = null; });
			return loading;
		};

		var update = function () {
			var term = field.value.trim();
			if (term.length < 1) { close(); return; }
			if (remote) {
				if (term.length >= 2) { ask(term); }
				return;
			}
			load().then(function () {
				if (!index || field.value.trim() !== term) { return; }
				render(window.RBMembers.search(index, term));
			});
		};

		field.setAttribute('role', 'combobox');
		field.setAttribute('aria-expanded', 'false');
		field.setAttribute('aria-autocomplete', 'list');
		field.addEventListener('focus', load);
		field.addEventListener('input', function () {
			clearTimeout(wait);
			// The list is local, so there is nothing to wait for. The debounce
			// is only there for the server-side fallback.
			wait = setTimeout(update, remote ? 250 : 0);
		});

		field.addEventListener('keydown', function (event) {
			if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
				if (list.hidden) { update(); return; }
				event.preventDefault();
				highlight(active + (event.key === 'ArrowDown' ? 1 : -1));
				return;
			}
			if (event.key === 'Enter' && !list.hidden && active >= 0) {
				event.preventDefault();
				choose(shown[active]);
				return;
			}
			if (event.key === 'Escape' && !list.hidden) {
				event.preventDefault();
				close();
			}
		});

		field.addEventListener('blur', close);
	});

	// --- Guest rooms: keep check-out after check-in --------------------------
	var from = document.getElementById('fran');
	var to = document.getElementById('till');
	if (from && to) {
		var sync = function () {
			if (!from.value) { return; }
			var min = new Date(from.value);
			min.setDate(min.getDate() + 1);
			to.min = min.toISOString().slice(0, 10);
			if (to.value && to.value <= from.value) { to.value = to.min; }
		};
		from.addEventListener('change', sync);
		sync();
	}
})();
