(() => {
  "use strict";

  const csrf = document.querySelector('meta[name="csrf-token"]')?.content || "";

  // Theme: stored value pins light/dark; absent follows the OS. Runs before
  // first paint via theme-init.js; this module keeps the toggle in sync.
  const themeToggle = document.querySelector("[data-theme-toggle]");
  const darkQuery = window.matchMedia("(prefers-color-scheme: dark)");

  function currentScheme() {
    const stored = localStorage.getItem("mirador.color-scheme");
    if (stored === "light" || stored === "dark") return stored;
    return darkQuery.matches ? "dark" : "light";
  }

  function syncThemeToggle() {
    const scheme = currentScheme();
    const next = scheme === "dark" ? "light" : "dark";
    themeToggle.setAttribute("aria-label", `Switch to ${next} theme`);
    themeToggle.setAttribute("aria-pressed", String(localStorage.getItem("mirador.color-scheme") === scheme));
  }

  function applyTheme(pref) {
    if (pref) {
      document.documentElement.setAttribute("data-theme", pref);
      localStorage.setItem("mirador.color-scheme", pref);
    } else {
      document.documentElement.removeAttribute("data-theme");
      localStorage.removeItem("mirador.color-scheme");
    }
    syncThemeToggle();
  }

  themeToggle.addEventListener("click", () => {
    const next = currentScheme() === "dark" ? "light" : "dark";
    const matchesOS = next === (darkQuery.matches ? "dark" : "light");
    // Always set data-theme so CSS colors/shadows apply. Only pin to
    // localStorage when the choice differs from the OS preference.
    document.documentElement.setAttribute("data-theme", next);
    if (matchesOS) {
      localStorage.removeItem("mirador.color-scheme");
    } else {
      localStorage.setItem("mirador.color-scheme", next);
    }
    syncThemeToggle();
  });

  darkQuery.addEventListener("change", () => {
    // Only auto-switch if user hasn't pinned a theme
    if (!localStorage.getItem("mirador.color-scheme")) {
      const scheme = darkQuery.matches ? "dark" : "light";
      document.documentElement.setAttribute("data-theme", scheme);
      syncThemeToggle();
    }
  });

  window.addEventListener("storage", (event) => {
    if (event.key !== "mirador.color-scheme") return;
    if (event.newValue === "light" || event.newValue === "dark") {
      document.documentElement.setAttribute("data-theme", event.newValue);
    } else {
      document.documentElement.removeAttribute("data-theme");
    }
    syncThemeToggle();
  });
  syncThemeToggle();

  // Theme menu: Corporate / Terminal. Sets the mirador_terminal cookie and
  // reloads so the server renders the matching body class and active button.
  document.addEventListener("click", (event) => {
    const button = event.target.closest("[data-set-theme]");
    if (!button) return;
    const terminal = button.dataset.setTheme === "terminal";
    document.cookie = `mirador_terminal=${terminal}; path=/; SameSite=Lax`;
    window.location.reload();
  });

  // Mobile sidebar drawer
  const sidebarToggle = document.querySelector("[data-sidebar-toggle]");
  const sidebar = document.querySelector(".sidebar");
  if (sidebarToggle && sidebar) {
    const setOpen = (open) => {
      document.body.classList.toggle("sidebar-open", open);
      sidebarToggle.setAttribute("aria-expanded", String(open));
      sidebarToggle.setAttribute("aria-label", open ? "Close navigation" : "Open navigation");
    };
    sidebarToggle.addEventListener("click", () => {
      setOpen(!document.body.classList.contains("sidebar-open"));
    });
    sidebar.querySelectorAll(".sidebar-nav a").forEach((link) => {
      link.addEventListener("click", () => {
        if (window.innerWidth <= 760) setOpen(false);
      });
    });
  }

  const accountDrawer = document.getElementById("account-drawer");
  const caseDrawer = document.getElementById("case-drawer");

  // Reflect whether either drawer is open on <body> so pages can squash their
  // content behind an open drawer (e.g. hide the calendar grid on the calendar
  // page so the drawer has the focus).
  function syncDrawerOpenClass() {
    document.body.classList.toggle("drawer-open", accountDrawer.open || caseDrawer.open);
  }
  accountDrawer.addEventListener("toggle", syncDrawerOpenClass);
  caseDrawer.addEventListener("toggle", syncDrawerOpenClass);

  // One save queue per drawer so a blur during an in-flight save waits its
  // turn instead of being dropped; a failed save never blocks later saves.
  const saveQueues = new WeakMap();
  function enqueueSave(dialog, action) {
    const previous = saveQueues.get(dialog) || Promise.resolve();
    const next = previous.then(action, action);
    saveQueues.set(dialog, next.catch(() => { }));
    return next;
  }

  function setSaveState(dialog, state) {
    const el = dialog.querySelector(".save-state");
    if (!el) return;
    el.dataset.state = state;
    el.textContent = state === "saving" ? "Saving…" : state === "saved" ? "Saved" : "Not saved";
    clearTimeout(el._timer);
    if (state === "saved") {
      el._timer = setTimeout(() => { el.dataset.state = ""; el.textContent = ""; }, 1500);
    }
  }

  let accountRecord = null;
  let caseRecord = null;
  async function saveAccountField(field, value, { onSuccess } = {}) {
    if (!accountRecord) return;
    const record = accountRecord;
    const accountId = record.id;
    return enqueueSave(accountDrawer, async () => {
      setSaveState(accountDrawer, "saving");
      try {
        const updated = await api("PUT", `/api/v1/accounts/${accountId}`, { [field]: value });
        // The drawer may have switched to another account while the save was
        // in flight; only apply the response to the record still on screen.
        const stillShown = accountRecord?.id === accountId;
        if (stillShown) accountRecord = updated;
        setSaveState(accountDrawer, "saved");
        if (onSuccess) onSuccess(updated);
        if (field === "tags") {
          const chips = (updated.tags || [])
            .map((tag) => `<span class="tag-chip" style="--tag-color: ${escapeHtml(tag.color)}">${escapeHtml(tag.name)}</span>`)
            .join("");
          if (stillShown) document.getElementById("drawer-account-tags").innerHTML = chips;
          document.querySelectorAll(`.account-row[data-account-id="${updated.id}"] .account-meta`).forEach((el) => {
            el.innerHTML = chips;
          });
          if (document.querySelector("input[name='tag']:checked")) reloadPreservingPanel();
        }
        if (stillShown && (field.startsWith("csm_") || field.startsWith("ae_"))) renderPersonPreview(field.split("_")[0]);
      } catch (error) {
        setSaveState(accountDrawer, "error");
        toast(error.message, true);
      }
    });
  }

  async function moveAccount(categoryId) {
    if (!accountRecord) return;
    const record = accountRecord;
    return enqueueSave(accountDrawer, async () => {
      setSaveState(accountDrawer, "saving");
      try {
        await api("PATCH", `/api/v1/accounts/${record.id}/move`, {
          category_id: Number(categoryId),
        });
        setSaveState(accountDrawer, "saved");
        reloadPreservingPanel();
      } catch (error) {
        setSaveState(accountDrawer, "error");
        toast(error.message, true);
      }
    });
  }

  async function saveCaseField(field, value, { onSuccess } = {}) {
    if (!caseRecord) return;
    const record = caseRecord;
    return enqueueSave(caseDrawer, async () => {
      setSaveState(caseDrawer, "saving");
      try {
        const updated = await api("PUT", `/api/v1/cases/${record.id}`, { [field]: value });
        const stillShown = caseRecord?.id === record.id;
        if (stillShown) caseRecord = updated;
        setSaveState(caseDrawer, "saved");
        if (onSuccess) onSuccess(updated);
        if (stillShown && field === "title") {
          document.getElementById("drawer-case-title").textContent = updated.title;
          document.querySelectorAll(`.case-row[data-case-id="${updated.id}"] .case-title`).forEach((el) => {
            el.textContent = updated.title;
          });
        }
        if (field === "due_date" || field === "completed") reloadPreservingPanel();
      } catch (error) {
        setSaveState(caseDrawer, "error");
        toast(error.message, true);
      }
    });
  }

  // Read a contenteditable URL/notes field back to the value the server expects.
  function readAccountField(el) {
    if (!el.isContentEditable) return el.value.trim();
    const field = el.dataset.accountField;
    if (field === "details") return serializeRichField(el).trim();
    const link = el.querySelector("a");
    if (link) {
      const href = link.getAttribute("href") || link.textContent.trim();
      // CSM/AE links must stay bare URLs for server-side URL validation.
      if (field === "csm_link" || field === "ae_link") return href;
      const text = link.textContent.trim();
      return text && text !== href ? `[${text}](${href})` : href;
    }
    return el.textContent.trim();
  }

  // Show the saved CSM/AE name as a clickable link under the edit fields.
  function renderPersonPreview(person) {
    const el = accountDrawer.querySelector(`[data-person-preview="${person}"]`);
    if (!el) return;
    const name = String(accountRecord[`${person}_name`] || "");
    const link = String(accountRecord[`${person}_link`] || "");
    if (!name && !link) {
      el.textContent = "Not set";
      return;
    }
    el.innerHTML = link
      ? `<a href="${escapeHtml(link)}" target="_blank" rel="noopener noreferrer">${escapeHtml(name || link)}</a>`
      : escapeHtml(name);
  }

  // Swap one CSM/AE section between the rendered name and its edit inputs.
  function setPersonEditing(person, editing) {
    const fieldset = accountDrawer.querySelector(`[data-person="${person}"]`);
    if (!fieldset) return;
    fieldset.querySelector(".person-view").hidden = editing;
    const edit = fieldset.querySelector("[data-person-edit-fields]");
    edit.hidden = !editing;
    if (editing) edit.querySelector("input").focus();
  }

  // Save the name field, splitting an optional markdown [name](url) into the
  // name and sfdc columns. There is no separate SFDC field in the drawer.
  async function saveNameField(el) {
    const raw = serializeRichField(el).trim();
    const m = raw.match(/^\[([^\]]*)\]\(([^)]*)\)$/);
    const name = m ? m[1].trim() : raw;
    const sfdc = m ? m[2].trim() : "";
    if (!name) {
      toast("Name is required", true);
      el.focus();
      return;
    }
    const previousName = String(accountRecord.name || "");
    const previousSfdc = String(accountRecord.sfdc || "");
    if (previousName === name && previousSfdc === sfdc) return;
    const accountId = accountRecord.id;
    setSaveState(accountDrawer, "saving");
    try {
      const updated = await api("PUT", `/api/v1/accounts/${accountId}`, { name, sfdc });
      // Only touch the drawer if it still shows this account; a click on
      // another account row while saving switches it in place.
      if (accountRecord?.id === accountId) {
        accountRecord = updated;
        setSaveState(accountDrawer, "saved");
        const nameValue = accountRecord.sfdc && accountRecord.sfdc.match(/^\[[^\]]*\]\([^)]*\)$/)
          ? accountRecord.sfdc
          : accountRecord.sfdc ? `[${accountRecord.name || accountRecord.sfdc}](${accountRecord.sfdc})` : (accountRecord.name || "");
        setRichField(el, nameValue);
        document.getElementById("drawer-account-title").textContent = accountRecord.name;
        document.getElementById("drawer-account-title").title = accountRecord.name;
      }
      document.querySelectorAll(`.account-name[data-id="${updated.id}"]`).forEach((btn) => {
        btn.textContent = updated.name;
      });
    } catch (error) {
      setSaveState(accountDrawer, "error");
      toast(error.message, true);
    }
  }

  accountDrawer.addEventListener("change", (event) => {
    const tag = event.target.closest("[data-account-tag]");
    if (tag) {
      const tags = [...accountDrawer.querySelectorAll("[data-account-tag]:checked")]
        .map((box) => ({ id: Number(box.dataset.accountTag) }));
      return saveAccountField("tags", tags);
    }
    const el = event.target.closest("[data-account-field]");
    if (!el) return;
    if (el.dataset.accountField === "category_id") return moveAccount(el.value);
  });

  accountDrawer.addEventListener("focusout", (event) => {
    const el = event.target.closest("[data-account-field]");
    if (!el) return;
    const field = el.dataset.accountField;
    const person = field.startsWith("csm_") ? "csm" : field.startsWith("ae_") ? "ae" : null;
    // Collapse back to the clickable name once focus leaves the person section.
    if (person && !el.closest(".person-field").contains(event.relatedTarget)) {
      setPersonEditing(person, false);
    }
    if (field === "category_id") return; // the change handler owns this field
    if (field === "name") return saveNameField(el);
    const raw = readAccountField(el);
    if (String(accountRecord[field] ?? "") === raw) return;
    saveAccountField(field, raw);
  });

  accountDrawer.addEventListener("click", (event) => {
    const edit = event.target.closest("[data-person-edit]");
    if (edit) return setPersonEditing(edit.dataset.personEdit, true);
    const button = event.target.closest("[data-account-churn]");
    if (!button) return;
    const raw = button.dataset.accountChurn;
    const newValue = raw === "" ? null : raw === "true";
    const oldValue = accountRecord?.churn_risk ?? null;
    accountDrawer.querySelectorAll("[data-account-churn]").forEach((b) => {
      b.setAttribute("aria-pressed", String(b === button));
    });
    saveAccountField("churn_risk", newValue, {
      onSuccess: () => {
        if (document.querySelector("input[name='churn']:checked")) reloadPreservingPanel();
        toast("Churn updated", false, {
          undoLabel: "Undo",
          undoAction: async () => {
            await saveAccountField("churn_risk", oldValue);
            toast("Undone");
            reloadPreservingPanel();
          },
        });
      },
    });
  });

  // Clicking a link inside editable URL fields opens the URL instead of placing
  // a caret in the contenteditable region.
  accountDrawer.addEventListener("click", (event) => {
    const link = event.target.closest('a');
    if (!link) return;
    // Check if the link is inside a contenteditable field we care about.
    const fieldDiv = link.closest('[contenteditable="true"][data-account-field]');
    if (!fieldDiv) return;
    const field = fieldDiv.dataset.accountField;
    if (!["name", "subdomain", "chatapp_channel", "details"].includes(field)) return;
    event.preventDefault();
    event.stopPropagation();
    const href = link.getAttribute("href");
    if (href) window.open(href, "_blank", "noopener,noreferrer");
  });

  // Enter in a CSM/AE edit field saves and collapses back to the name.
  accountDrawer.addEventListener("keydown", (event) => {
    if (event.key === "Enter" && event.target.closest(".person-field")) {
      event.preventDefault();
      event.target.blur();
    }
  });

  caseDrawer.addEventListener("change", (event) => {
    const el = event.target.closest("[data-case-field]");
    if (!el) return;
    if (el.dataset.caseField === "completed") {
      const newCompleted = el.checked;
      const oldCompleted = !newCompleted;
      return saveCaseField("completed", newCompleted, {
        onSuccess: () => {
          if (newCompleted) celebrateCompletion(el);
          toast(newCompleted ? "Marked complete" : "Reopened", false, {
            undoLabel: "Undo",
            undoAction: async () => {
              await saveCaseField("completed", oldCompleted);
              toast("Undone");
              reloadPreservingPanel();
            },
          });
        },
      });
    }
    if (el.dataset.caseField === "due_date") return saveCaseField("due_date", el.value);
  });

  caseDrawer.addEventListener("focusout", (event) => {
    const el = event.target.closest("[data-case-field]");
    if (!el) return;
    const field = el.dataset.caseField;
    if (field === "completed" || field === "due_date") return; // the change handler owns these
    const raw = el.isContentEditable ? serializeRichField(el).trim() : el.value.trim();
    if (field === "title" && !raw) {
      toast("Title is required", true);
      el.focus();
      return;
    }
    if (String(caseRecord[field] || "") === raw) return;
    saveCaseField(field, raw);
  });

  // Clicking a link inside the case ticket field opens the URL instead of placing
  // a caret in the contenteditable region.
  caseDrawer.addEventListener("click", (event) => {
    const link = event.target.closest('a');
    if (!link) return;
    const fieldDiv = link.closest('[contenteditable="true"][data-case-field="ticket"]');
    if (!fieldDiv) return;
    event.preventDefault();
    event.stopPropagation();
    const href = link.getAttribute("href");
    if (href) window.open(href, "_blank", "noopener,noreferrer");
  });

  // Click-to-complete for case-check icon inside the case drawer.
  caseDrawer.addEventListener("click", (event) => {
    const caseCheck = event.target.closest("[data-case-field=\"completed\"]");
    if (!caseCheck) return;
    event.preventDefault();
    const caseId = caseRecord?.id;
    if (!caseId) return;
    const newCompleted = caseCheck.getAttribute("aria-checked") !== "true";
    const oldCompleted = !newCompleted;
    saveCaseField("completed", newCompleted, {
      onSuccess: () => {
        caseCheck.setAttribute("aria-checked", newCompleted);
        caseCheck.setAttribute("alt", newCompleted ? "Completed" : "Incomplete");
        caseCheck.classList.toggle("case-check-empty", !newCompleted);
        if (newCompleted) celebrateCompletion(caseCheck);
        toast(newCompleted ? "Marked complete" : "Reopened", false, {
          undoLabel: "Undo",
          undoAction: async () => {
            await saveCaseField("completed", oldCompleted);
            toast("Undone");
            reloadPreservingPanel();
          },
        });
      },
    });
  });

  // Click-to-toggle Show done from the header tick icon.
  document.addEventListener("click", async (event) => {
    const showDone = event.target.closest("[data-toggle-show-done]");
    if (!showDone) return;
    event.preventDefault();
    event.stopPropagation();
    const newDone = showDone.getAttribute("aria-checked") !== "true";
    const url = new URL(window.location.href);
    if (newDone) {
      url.searchParams.set("show_done", "1");
    } else {
      url.searchParams.delete("show_done");
    }
    showDone.setAttribute("aria-checked", newDone);
    showDone.classList.toggle("case-check-empty", !newDone);
    saveScroll();
    await applyFilter(url.toString(), window.scrollY);
    // The account drawer lives outside <main>, so applyFilter's swap
    // doesn't reach it. Refresh its case list to match the new filter.
    if (accountDrawer.open && panelView?.accountId) {
      renderAccountCases(panelView.accountId, newDone);
    }
  });

  const toastElement = document.getElementById("toast");
  const toastMessage = document.getElementById("toast-message");
  const toastUndo = document.getElementById("toast-undo");
  const toastClose = document.getElementById("toast-close");
  let toastTimer = null;
  let filterLock = false;

  function toastHost() {
    const modals = document.querySelectorAll("dialog[open]");
    for (let i = modals.length - 1; i >= 0; i--) {
      if (modals[i].matches(":modal")) return modals[i];
    }
    return document.body;
  }

  function toast(message, isError = false, { undoLabel = "Undo", undoAction } = {}) {
    if (!toastElement || !toastMessage) return;
    toastMessage.textContent = message;
    toastElement.classList.toggle("error", Boolean(isError));
    toastElement.classList.add("show");
    // A modal dialog paints its backdrop above every z-index, so the toast has
    // to live inside the topmost open modal to stay visible. Recompute on each
    // call so it returns to the body once that dialog closes.
    const host = toastHost();
    if (toastElement.parentElement !== host) host.appendChild(toastElement);
    clearTimeout(toastTimer);
    // Undo toasts stay visible longer so the user has time to click Undo.
    toastTimer = setTimeout(() => toastElement.classList.remove("show"), undoAction ? 8000 : 3600);

    // Show/hide the undo button and wire its action.
    if (undoAction && toastUndo) {
      toastUndo.textContent = undoLabel;
      toastUndo.style.display = "";
      const undoClick = async (e) => {
        e.stopPropagation();
        e.preventDefault();
        toastElement.classList.remove("show");
        clearTimeout(toastTimer);
        try {
          await undoAction();
        } catch (err) {
          toast(err.message, true);
        }
      };
      const newHandler = undoClick;
      toastUndo.removeEventListener("click", toastUndo._handler);
      toastUndo.addEventListener("click", newHandler);
      toastUndo._handler = newHandler;
    } else if (toastUndo) {
      toastUndo.style.display = "none";
      toastUndo.removeEventListener("click", toastUndo._handler);
      toastUndo._handler = null;
    }
  }

  // Dismiss the toast when the user clicks its close button.
  if (toastClose) {
    toastClose.addEventListener("click", () => {
      toastElement.classList.remove("show");
      clearTimeout(toastTimer);
    });
  }

  function escapeHtml(value) {
    const div = document.createElement("div");
    div.textContent = value;
    return div.innerHTML;
  }

  // Details and notes are stored as Markdown. marked handles GFM tables; the
  // DOMPurify hook below strips unsafe HTML and forces every link to open in a
  // new tab with noopener/noreferrer.
  if (window.DOMPurify) {
    window.DOMPurify.addHook("afterSanitizeAttributes", (node) => {
      if (node.tagName === "A") {
        node.setAttribute("target", "_blank");
        node.setAttribute("rel", "noopener noreferrer");
      }
    });
  }

  function renderMarkdown(value) {
    const text = String(value ?? "").trim();
    if (!text) return "";
    if (!window.marked || !window.DOMPurify) {
      return escapeHtml(text).replace(/\n/g, "<br>");
    }
    return window.DOMPurify.sanitize(
      window.marked.parse(text, { gfm: true, breaks: true }),
      { ADD_ATTR: ["target"] }
    );
  }

  // A details/notes field renders Markdown when idle and switches to plain
  // Markdown source when focused, so tables keep their pipe syntax and links
  // stay clickable while the field is not being edited.
  function isMarkdownField(el) {
    return Boolean(el && el.classList.contains("notes-field") && el.hasAttribute("data-rich"));
  }

  function initMarkdownField(div) {
    if (div.dataset.raw === undefined) {
      div.dataset.raw = div.textContent.replace(/\u00a0/g, " ").trim();
      div.dataset.editing = "1";
      div.setAttribute("contenteditable", "true");
    }
    if (!div.hasAttribute("tabindex")) div.tabIndex = 0;
  }

  // Wrap tables in a scrollable container so wide tables (e.g. copied from
  // Slack) scroll horizontally instead of crushing columns and wrapping
  // values like dates across lines. Used by both renderMarkdownView and
  // renderNote so account details and case notes look the same.
  function wrapTables(root) {
    root.querySelectorAll("table").forEach((table) => {
      if (table.parentElement?.classList.contains("table-wrap")) return;
      const wrap = document.createElement("div");
      wrap.className = "table-wrap";
      table.parentElement.insertBefore(wrap, table);
      wrap.appendChild(table);
    });
  }

  function renderMarkdownView(div) {
    div.dataset.editing = "0";
    div.setAttribute("contenteditable", "false");
    div.setAttribute("aria-readonly", "true");
    div.innerHTML = div.dataset.raw.trim() ? renderMarkdown(div.dataset.raw) : "";
    wrapTables(div);
  }

  function editMarkdownField(div) {
    if (!isMarkdownField(div)) return;
    initMarkdownField(div);
    if (div.dataset.editing !== "1") {
      div.dataset.editing = "1";
      div.setAttribute("contenteditable", "true");
      div.removeAttribute("aria-readonly");
      div.textContent = div.dataset.raw;
    }
    div.focus();
    const range = document.createRange();
    range.selectNodeContents(div);
    range.collapse(false);
    const selection = window.getSelection();
    selection.removeAllRanges();
    selection.addRange(range);
  }

  function finishMarkdownField(div) {
    if (!isMarkdownField(div) || div.dataset.editing !== "1") return;
    div.dataset.raw = div.innerText.replace(/\u00a0/g, " ").trim();
    renderMarkdownView(div);
    if (div.dataset.field) syncUrlField(div);
  }

  // renderLink turns a stored value into a safe external link. It supports the
  // markdown-style [text](url) pattern so users can store a display name with
  // the link, for example "[Google](https://www.google.com/?hl=es)". A plain
  // URL renders as <a href="url">url</a>. Non-URL text is shown as-is.
  // If a markdown link is followed by additional text (e.g. "[name](url) (archived)"),
  // the link portion is rendered as a clickable link and the trailing text is appended.
  function renderLink(value) {
    const s = String(value).trim();
    if (!s) return "—";
    // Match markdown link at start, optionally followed by whitespace and trailing text
    const m = s.match(/^\[([^\]]*)\]\(([^)]*)\)(\s+(.*))?$/);
    if (m) {
      const linkHtml = `<a href="${escapeHtml(m[2])}" target="_blank" rel="noopener noreferrer">${escapeHtml(m[1])}</a>`;
      return m[4] ? `${linkHtml} ${escapeHtml(m[4])}` : linkHtml;
    }
    if (!s.startsWith("http://") && !s.startsWith("https://")) {
      return escapeHtml(s);
    }
    return `<a href="${escapeHtml(s)}" target="_blank" rel="noopener noreferrer">${escapeHtml(s)}</a>`;
  }

  // renderUrlFieldValue renders an account URL field in an edit dialog. CSM/AE
  // links show the matching name as the link text; other fields use renderLink.
  function renderUrlFieldValue(field, value, displayName) {
    if (!value) return "";
    if ((field === "csm_link" || field === "ae_link") && displayName) {
      return `<a href="${escapeHtml(value)}" target="_blank" rel="noopener noreferrer">${escapeHtml(displayName)}</a>`;
    }
    return renderLink(value);
  }

  // Sync the plain text of a contenteditable field back to its hidden input.
  function syncUrlField(div) {
    const field = div.dataset.field;
    const form = div.closest("form");
    if (!field || !form) return;
    const hidden = form.querySelector(`input[name="${field}"]`);
    if (!hidden) return;
    if (div.hasAttribute("data-rich")) {
      hidden.value = serializeRichField(div);
      return;
    }
    const link = div.querySelector("a");
    if (link) {
      const href = link.getAttribute("href") || link.textContent.trim();
      const text = link.textContent.trim();
      // CSM/AE links must stay bare URLs for server-side URL validation.
      // Other URL fields keep a custom display name as [text](url).
      if (field === "csm_link" || field === "ae_link") {
        hidden.value = href;
      } else if (text && text !== href) {
        hidden.value = `[${text}](${href})`;
      } else {
        hidden.value = href;
      }
    } else {
      const text = div.textContent.trim();
      hidden.value = text;
      // Auto-link plain URLs so they render as clickable hyperlinks.
      if (text && /^https?:\/\//.test(text)) {
        div.innerHTML = renderLink(text);
      }
    }
  }

  // Serialize contenteditable content back to plain text. Markdown fields keep
  // their raw source; other rich fields turn links into [text](url) and
  // preserve line breaks.
  function serializeRichField(root) {
    if (isMarkdownField(root)) {
      if (root.dataset.editing === "1") {
        return root.innerText.replace(/\u00a0/g, " ").trim();
      }
      return String(root.dataset.raw ?? "");
    }
    let out = "";
    const walk = (node) => {
      if (node.nodeType === Node.TEXT_NODE) {
        out += node.nodeValue;
        return;
      }
      if (node.nodeType !== Node.ELEMENT_NODE) return;
      if (node.tagName === "BR") {
        out += "\n";
        return;
      }
      if (node.tagName === "A") {
        out += `[${node.textContent.trim()}](${node.getAttribute("href") || ""})`;
        return;
      }
      const block = node.tagName === "DIV" || node.tagName === "P" || node.tagName === "LI";
      if (block && out && !out.endsWith("\n")) out += "\n";
      node.childNodes.forEach(walk);
      if (block && !out.endsWith("\n")) out += "\n";
    };
    walk(root);
    return out.replace(/\u00a0/g, " ").replace(/\n{3,}/g, "\n\n").trim();
  }

  // Fill a contenteditable field. Markdown fields render in place; other rich
  // fields keep the single-link representation used by URL fields.
  function setRichField(div, value) {
    if (!div) return;
    const text = String(value ?? "");
    if (isMarkdownField(div)) {
      div.dataset.raw = text;
      renderMarkdownView(div);
      if (!div.hasAttribute("tabindex")) div.tabIndex = 0;
      return;
    }
    div.innerHTML = text.trim() ? renderLink(text) : "";
  }

  // Fill a form's rich field (hidden input + contenteditable editor).
  function setFormRichField(form, name, value) {
    const text = String(value ?? "");
    if (form.elements[name]) form.elements[name].value = text;
    const field = form.querySelector(`[data-field="${name}"][data-rich]`);
    if (field) setRichField(field, text);
  }

  // Fill a form's notes field (hidden input + contenteditable editor).
  function setFormNotes(form, value) {
    setFormRichField(form, "notes", value);
  }

  // Insert a node at the caret inside a contenteditable field.
  function insertNodeAtCursor(node) {
    const selection = window.getSelection();
    if (!selection || !selection.rangeCount) return;
    const range = selection.getRangeAt(0);
    range.deleteContents();
    range.insertNode(node);
    range.setStartAfter(node);
    range.collapse(true);
    selection.removeAllRanges();
    selection.addRange(range);
  }

  // Sync contenteditable URL fields to their hidden inputs before submit.
  // Markdown fields render when idle, so they are matched without requiring
  // contenteditable to be on.
  function syncAllUrlFields(form) {
    form.querySelectorAll('[data-field][data-rich], [contenteditable="true"][data-field]').forEach(syncUrlField);
  }

  // escapeAttr escapes a value for use inside a double-quoted HTML attribute.
  function escapeAttr(value) {
    return escapeHtml(String(value ?? "")).replace(/"/g, "&quot;");
  }

  // renderNote renders free-form details and notes as Markdown. Wraps tables
  // so they scroll horizontally instead of crushing columns (shared with the
  // account Details field via wrapTables).
  function renderNote(value) {
    const html = renderMarkdown(value);
    const tmp = document.createElement("div");
    tmp.innerHTML = html;
    wrapTables(tmp);
    return tmp.innerHTML;
  }

  // Markdown fields render when idle; a click (or Enter/F2) opens the raw
  // Markdown for editing. Links keep working because they are only rendered
  // while the field is not contenteditable.
  document.addEventListener("click", (event) => {
    const div = event.target.closest?.('[data-rich].notes-field');
    if (!div || event.target.closest("a") || div.dataset.editing === "1") return;
    event.preventDefault();
    editMarkdownField(div);
  });

  document.addEventListener("keydown", (event) => {
    const div = event.target.closest?.('[data-rich].notes-field');
    if (!div || div.dataset.editing === "1") return;
    if (event.key !== "Enter" && event.key !== "F2") return;
    event.preventDefault();
    editMarkdownField(div);
  });

  // Keep the raw Markdown current while typing so autosave handlers see it.
  document.addEventListener("input", (event) => {
    const div = event.target.closest?.('[data-rich].notes-field');
    if (!div || div.dataset.editing !== "1") return;
    div.dataset.raw = div.innerText.replace(/\u00a0/g, " ");
  });

  // Render Markdown back and sync hidden inputs when the field loses focus.
  document.addEventListener("focusout", (event) => {
    const div = event.target.closest?.('[data-rich].notes-field');
    if (div) finishMarkdownField(div);
  });

  // Sync contenteditable fields when they lose focus. Delegated so fields
  // rendered later (panel forms, case details) work too.
  document.addEventListener("focusout", (event) => {
    const div = event.target.closest?.('[contenteditable="true"][data-field]');
    if (div) syncUrlField(div);
  });

  document.querySelectorAll('[data-rich].notes-field').forEach(initMarkdownField);

  // Wrap any table still outside a scrollable container (e.g. server-rendered
  // tables from Go templates) so wide tables scroll horizontally instead of
  // crushing columns. Skips tables that already have dedicated layouts.
  document.querySelectorAll("table").forEach((table) => {
    if (table.parentElement?.classList.contains("table-wrap")) return;
    if (table.closest(".calendar, .api-table")) return;
    const wrap = document.createElement("div");
    wrap.className = "table-wrap";
    table.parentElement.insertBefore(wrap, table);
    wrap.appendChild(table);
  });

  // Pasting into a Markdown field inserts plain text so the raw source stays
  // valid. Other rich fields turn a pasted URL into a link.
  document.addEventListener("paste", (event) => {
    const div = event.target.closest?.('[contenteditable="true"][data-rich]');
    if (!div) return;
    const text = event.clipboardData?.getData("text/plain")?.trim();
    if (!text) return;
    if (isMarkdownField(div)) {
      event.preventDefault();
      insertNodeAtCursor(document.createTextNode(text));
      div.dataset.raw = div.innerText.replace(/\u00a0/g, " ");
      return;
    }
    if (!/^https?:\/\/\S+$/.test(text)) return;
    // Rich pastes (a copied link with its label) are handled by the browser.
    if (event.clipboardData?.types?.includes("text/html")) return;
    event.preventDefault();
    const link = document.createElement("a");
    link.href = text;
    link.textContent = text;
    link.target = "_blank";
    link.rel = "noopener noreferrer";
    insertNodeAtCursor(link);
    syncUrlField(div);
  });

  async function api(method, path, body) {
    const options = {
      method,
      headers: {
        "X-CSRF-Token": csrf,
        "Accept": "application/json",
      },
    };
    if (body !== undefined) {
      options.headers["Content-Type"] = "application/json";
      options.body = JSON.stringify(body);
    }
    const response = await fetch(path, options);
    const text = await response.text();
    let data = null;
    if (text) {
      try {
        data = JSON.parse(text);
      } catch {
        data = null;
      }
    }
    if (!response.ok) {
      throw new Error(data?.error || `Request failed (${response.status})`);
    }
    return data;
  }

  function formObject(form) {
    const data = {};
    for (const element of form.elements) {
      if (!element.name || element.disabled) continue;
      if (element.type === "checkbox" && element.name === "tag_ids") {
        if (!Array.isArray(data.tags)) data.tags = [];
      }
    }
    for (const element of form.elements) {
      if (!element.name || element.disabled) continue;
      if (element.type === "checkbox") {
        if (element.name === "tag_ids") {
          if (element.checked) data.tags.push({ id: Number(element.value) });
        } else {
          data[element.name] = element.checked;
        }
      } else if (element.type === "number") {
        if (element.value !== "") data[element.name] = Number(element.value);
      } else if (element.type === "file") {
        continue;
      } else if (element.type === "date") {
        // due_date is sent even when empty: empty means the case has no due
        // date, while omitting it falls back to today on the server.
        if (element.value !== "" || element.name === "due_date") data[element.name] = element.value;
      } else {
        data[element.name] = element.value;
      }
    }
    delete data.id;
    return data;
  }

  function closeDialog(dialog) {
    if (dialog && typeof dialog.close === "function") dialog.close();
  }

  document.addEventListener("click", async (event) => {
    const close = event.target.closest("[data-close-dialog]");
    if (close) {
      closeDialog(close.closest("dialog"));
      return;
    }
    const closeCategory = event.target.closest("[data-close-category]");
    if (closeCategory) {
      const details = closeCategory.closest("details");
      if (details) details.open = false;
      return;
    }
    const aboutButton = event.target.closest("[data-open-about]");
    if (aboutButton) {
      const dialog = document.getElementById("about-dialog");
      const input = dialog?.querySelector("[name=user_email]");
      if (dialog && input) {
        try {
          const settings = await api("GET", "/api/v1/settings");
          input.value = settings?.user_email || "";
        } catch {
          input.value = "";
        }
        dialog.showModal();
      }
    }
    const importButton = event.target.closest("[data-open-import]");
    if (importButton) {
      document.getElementById("import-dialog")?.showModal();
    }
    const exportButton = event.target.closest("[data-open-export]");
    if (exportButton) {
      document.getElementById("export-dialog")?.showModal();
    }
  });

  // New item dropdown menu.
  const newMenu = document.querySelector(".new-menu");
  const newForms = document.getElementById("new-forms");

  function closeNewMenu() {
    if (newMenu) newMenu.hidden = true;
    const toggle = document.querySelector("[data-new-menu]");
    if (toggle) toggle.classList.remove("open");
  }

  function showNewForm(kind) {
    if (!newForms) return;
    newForms.querySelectorAll("form").forEach((form) => {
      form.hidden = form.dataset.kind !== `${kind}-create`;
    });
  }

  document.addEventListener("click", (event) => {
    const newToggle = event.target.closest("[data-new-menu]");
    if (newToggle) {
      event.stopPropagation();
      const isOpen = newMenu.hidden;
      if (newMenu) newMenu.hidden = !newMenu.hidden;
      newToggle.classList.toggle("open", isOpen);
      return;
    }
    const newItem = event.target.closest("[data-new-form]");
    if (newItem) {
      closeNewMenu();
      showNewForm(newItem.dataset.newForm);
      return;
    }
    const closeNew = event.target.closest("[data-close-new-form]");
    if (closeNew) {
      const form = closeNew.closest("form");
      if (form) form.hidden = true;
      return;
    }
    if (!event.target.closest(".new-actions") && !event.target.closest(".new-forms")) {
      closeNewMenu();
    }
  });

  // Refresh the current view in place, keeping the open details panel and
  // scroll position. applyFilter falls back to a real navigation on fetch
  // failure, so this never leaves the page half-updated.
  function reloadPreservingPanel() {
    applyFilter(window.location.href, window.scrollY);
  }

  // Reload after a drag reorder without jumping back to the top of the page.
  // Also keeps the open details panel, since dragging an account or case while
  // its details are open must not close them.
  function reloadPreservingScroll() {
    reloadPreservingPanel();
  }

  // Restore the position saved by reloadPreservingScroll. Runs once per load
  // and is scoped to the same path so an unrelated page never inherits it.
  function restoreScrollPosition() {
    let state = null;
    try {
      state = JSON.parse(sessionStorage.getItem("mirador.scroll") || "null");
      sessionStorage.removeItem("mirador.scroll");
    } catch (error) {
      state = null;
    }
    if (!state || state.path !== window.location.pathname + window.location.search) return;
    const apply = () => {
      const main = document.querySelector("main.container");
      if (main && state.container) main.scrollTop = state.container;
      const splitLeft = document.querySelector(".split-left");
      if (splitLeft && state.splitLeft) splitLeft.scrollTop = state.splitLeft;
    };
    apply();
    // Re-apply after the first layout pass in case the browser resets it.
    requestAnimationFrame(() => requestAnimationFrame(apply));
  }

  restoreScrollPosition();

  document.addEventListener("submit", async (event) => {
    const form = event.target;
    if (!(form instanceof HTMLFormElement)) return;
    if (form.id === "import-form") return;
    if (!form.dataset.api) return;

    event.preventDefault();
    syncAllUrlFields(form);
    const method = form.dataset.method || "POST";
    let path = form.dataset.api;
    const kind = form.dataset.kind || "";

    try {
      const data = formObject(form);
      if (data.category_id !== undefined) data.category_id = Number(data.category_id);
      if (form.dataset.accountId) data.account_id = Number(form.dataset.accountId);
      if (data.churn_risk === "true") data.churn_risk = true;
      else if (data.churn_risk === "false") data.churn_risk = false;
      else if (data.churn_risk === "") data.churn_risk = null;

      if (kind === "category-edit" || kind === "case-edit" || kind === "tag-edit") {
        const id = form.elements.id?.value;
        if (!id) throw new Error("Missing record id");
        path += `/${id}`;
      }

      await api(method, path, data);
      // Inline forms inside the details drawers (e.g. add case) must not
      // close the drawer they live in: its close event clears panelView and
      // the view would be lost. Only the standalone edit dialogs close.
      const hostDialog = form.closest("dialog");
      if (hostDialog !== accountDrawer && hostDialog !== caseDrawer) closeDialog(hostDialog);
      toast("Saved");
      // When the case was edited from a details panel, refresh that view in
      // place instead of reloading back to the accounts list.
      if (kind === "case-edit" && panelView) {
        if (panelView.type === "case") {
          // On the Due date page a case edit can change its date group, so
          // reload the list and restore the same case panel afterwards.
          if (panelView.origin === "cases") {
            reloadPreservingPanel();
            return;
          }
          openCaseDetails(panelView.caseId, panelView.accountId, panelView.origin);
        } else {
          openAccountDetails(panelView.accountId);
        }
        return;
      }

      // Creating a case from the account details panel should return to that
      // same panel instead of dropping back to the accounts list.
      if (kind === "case-create" && panelView?.type === "account") {
        reloadPreservingPanel();
        return;
      }

      setTimeout(reloadPreservingPanel, 180);
    } catch (error) {
      toast(error.message, true);
    }
  });

  // Close any open facet menu when clicking outside or pressing Escape.
  // Attached once; uses live queries so it stays correct after swaps.
  const closeFacetMenus = () => {
    document.querySelectorAll("details.facet-menu[open]").forEach((menu) => {
      menu.open = false;
    });
  };
  document.addEventListener("click", (event) => {
    if (!event.target.closest("details.facet-menu")) closeFacetMenus();
  });
  document.addEventListener("keydown", (event) => {
    if (event.key === "Escape") closeFacetMenus();
  });

  // Filter bar: every control applies without a full page reload. The fetch
  // below swaps the filter bar and <main> with the server-rendered result, so
  // scroll position and focus are preserved.
  function initFilterForm(ff) {
    let searchTimer;
    let radioTimer;
    ff.addEventListener("input", (event) => {
      if (!event.target.matches("input[type='search']")) return;
      clearTimeout(searchTimer);
      searchTimer = setTimeout(() => ff.requestSubmit(), 300);
    });

    const facetMenus = Array.from(ff.querySelectorAll("details.facet-menu"));
    const openFacet = new URLSearchParams(window.location.search).get("open");
    if (openFacet) {
      facetMenus.find((menu) => menu.dataset.facet === openFacet)?.setAttribute("open", "");
    }
    facetMenus.forEach((menu) => {
      menu.addEventListener("toggle", () => {
        if (menu.open) {
          facetMenus.forEach((other) => {
            if (other !== menu) other.open = false;
          });
          return;
        }
        const url = new URL(window.location.href);
        if (url.searchParams.get("open") === menu.dataset.facet) {
          url.searchParams.delete("open");
          history.replaceState(null, "", url);
        }
      });
    });

    ff.addEventListener("change", (event) => {
      if (filterLock) return;
      if (event.target.matches("select")) {
        ff.requestSubmit();
        return;
      }
      if (event.target.matches("input[type='checkbox']")) {
        const menu = event.target.closest("details.facet-menu");
        if (menu) updateBadge(menu);
        ff.requestSubmit();
        return;
      }
      if (event.target.matches("input[type='radio']")) {
        // Arrowing through a radio group should not navigate per keypress.
        clearTimeout(radioTimer);
        radioTimer = setTimeout(() => ff.requestSubmit(), 400);
      }
    });

    // Radio buttons and the Show done checkbox live outside the filter form
    // (in the header), so listen at the document level for changes.
    // Use .closest() because clicking the label text targets the <label>,
    // not the <input> inside it.
    document.addEventListener("change", (event) => {
      if (filterLock) return;
      const radio = event.target.closest("input[name='status'][type='radio']");
      if (radio) {
        const url = new URL(window.location.href);
        url.searchParams.set("status", radio.value);
        saveScroll();
        applyFilter(url.toString(), window.scrollY);
        return;
      }
      const checkbox = event.target.closest("input[name='show_done'][type='checkbox']");
      if (checkbox) {
        const url = new URL(window.location.href);
        if (checkbox.checked) {
          url.searchParams.set("show_done", "1");
        } else {
          url.searchParams.delete("show_done");
        }
        saveScroll();
        applyFilter(url.toString(), window.scrollY);
        // The account drawer lives outside <main>, so applyFilter's swap
        // doesn't reach it. Refresh its case list to match the new filter.
        if (accountDrawer.open && panelView?.accountId) {
          renderAccountCases(panelView.accountId, checkbox.checked);
        }
        return;
      }
    });
    ff.addEventListener("click", (event) => {
      if (filterLock) return;
      const link = event.target.closest("a");
      if (!link) return;
      const href = new URL(link.href, window.location.href);
      if (href.origin === window.location.origin && href.pathname === window.location.pathname) {
        event.preventDefault();
        saveScroll();
        applyFilter(href.toString(), window.scrollY);
      }
    });
    ff.addEventListener("submit", async (event) => {
      event.preventDefault();
      if (filterLock) return;
      clearTimeout(searchTimer);
      clearTimeout(radioTimer);
      saveScroll();
      const params = new URLSearchParams();
      for (const [key, raw] of new FormData(ff)) {
        const value = String(raw).trim();
        if (value) params.append(key, value);
      }
      const url = new URL(ff.action, window.location.href);
      url.search = params.toString();
      if (url.toString() === window.location.href) return;
      const scrollY = window.scrollY;
      await applyFilter(url.toString(), scrollY);
    });
  }

  // Update a facet menu's count badge from its checked checkboxes.
  function updateBadge(menu) {
    const summary = menu.querySelector("summary");
    const count = menu.querySelectorAll("input[type='checkbox']:checked").length;
    const existing = summary.querySelector(".facet-count");
    if (count > 0) {
      if (existing) existing.textContent = count;
      else summary.insertAdjacentHTML("beforeend", " <span class='facet-count'>" + count + "</span>");
    } else if (existing) {
      existing.remove();
    }
  }

  // Refresh all facet badge counts from current checkbox states.
  function refreshAllBadges() {
    document.querySelectorAll("details.facet-menu").forEach(updateBadge);
  }

  async function applyFilter(url, scrollY) {

    if (filterLock) return;
    filterLock = true;

    try {
      const res = await fetch(url, { headers: { "X-Requested-With": "Fetch" } });
      if (!res.ok) {
        window.location.href = url;
        return;
      }
      const html = await res.text();
      const doc = new DOMParser().parseFromString(html, "text/html");

      const newFilter = doc.querySelector("[data-filter-form]");
      const newMain = doc.querySelector("main");
      const oldFilter = document.querySelector("[data-filter-form]");
      const oldMain = document.querySelector("main");

      // Remember which facet menus are open before replacing innerHTML.
      const openMenus = Array.from(
        document.querySelectorAll("details.facet-menu[open]")
      ).map((m) => m.dataset.facet);

      // Save search input value and cursor position before replacement — the
      // element is recreated by innerHTML so its focus and selection are lost.
      // Only restore the focus when the user was actually typing there: grabbing
      // focus for every facet click pops the browser's autocomplete history.
      const searchInput = oldFilter ? oldFilter.querySelector("input[type='search']") : null;
      const searchHadFocus = searchInput !== null && document.activeElement === searchInput;
      const searchValue = searchInput ? searchInput.value : "";
      const searchStart = searchInput ? searchInput.selectionStart : 0;
      const searchEnd = searchInput ? searchInput.selectionEnd : 0;

      // Replace innerHTML of filter bar and <main> — server-rendered content
      // always has correct badge counts and checked states. Elements stay in
      // place so there's no focus loss or scroll jump.
      if (newFilter && oldFilter) oldFilter.innerHTML = newFilter.innerHTML;
      if (newMain && oldMain) oldMain.innerHTML = newMain.innerHTML;

      // Restore value and, only if it was there before, focus and cursor
      // position — so typing into the search keeps working, but clicking a
      // filter no longer jumps the cursor into the search box.
      const newSearchInput = oldFilter ? oldFilter.querySelector("input[type='search']") : null;
      if (newSearchInput) {
        newSearchInput.value = searchValue;
        if (searchHadFocus) {
          newSearchInput.setSelectionRange(searchStart, searchEnd);
          newSearchInput.focus({ preventScroll: true });
        }
      }

      // Guarantee badge counts are correct from current checkbox states.
      refreshAllBadges();

      // Strip the temporary `open=` param and push the clean URL.
      const cleanUrl = new URL(url);
      cleanUrl.searchParams.delete("open");
      // A refresh of the current view must not add a back-button entry.
      const sameUrl = cleanUrl.href === window.location.href;
      history[sameUrl ? "replaceState" : "pushState"](null, "", cleanUrl.toString());

      // Update the page title for client-side navigations so screen readers
      // and browser tabs reflect the current view.
      const newTitle = doc.querySelector("title");
      if (newTitle) document.title = newTitle.textContent;

      // Reopen the facet menus that were open before the replacement.
      openMenus.forEach((facet) => {
        const menu = oldFilter.querySelector(`details.facet-menu[data-facet="${facet}"]`);
        if (menu) menu.setAttribute("open", "");
      });

      // Restore scroll aggressively: immediately, in the next frame, and on
      // timeout. Reopening menus above scrolls them into view asynchronously,
      // so we apply our scroll after the browser's layout.
      window.scrollTo(0, scrollY);
      requestAnimationFrame(() => window.scrollTo(0, scrollY));
      setTimeout(() => window.scrollTo(0, scrollY), 0);

      // If an account or case drawer was open before the swap, re-open it so
      // the content is restored after the <main> innerHTML swap wiped it.
      restorePanelView(panelView);

      initExpandButtons();
      syncDetailsAria();
      setupCaseDrag(oldMain);
      setupCategoryDrag(oldMain);
    } finally {
      filterLock = false;
    }
  }

  // Remember scroll position per URL so back/forward doesn't jump to top.
  const scrollPositions = new Map();
  const saveScroll = () => scrollPositions.set(window.location.href, window.scrollY);
  const restoreScroll = () => {
    const saved = scrollPositions.get(window.location.href);
    if (saved !== undefined) window.scrollTo(0, saved);
  };

  const filterForm = document.querySelector("[data-filter-form]");
  if (filterForm) initFilterForm(filterForm);

  window.addEventListener("popstate", async () => {
    restoreScroll();
    await applyFilter(window.location.href, window.scrollY);
  });

  // Expand/collapse category persists in the database. Re-runnable so it can
  // re-attach listeners after an in-place filter swap.
  function initExpandButtons() {
    document.querySelectorAll("[data-expand-category]").forEach((button) => {
      button.addEventListener("click", async () => {
        try {
          const expanded = button.dataset.expanded === "1";
          await api("PUT", `/api/v1/categories/${button.dataset.expandCategory}`, { expanded: !expanded });
          reloadPreservingPanel();
        } catch (error) {
          toast(error.message, true);
        }
      });
    });
  }
  initExpandButtons();

  // Sync aria-expanded on <summary> elements inside <details> so screen
  // readers know whether a disclosure (facet menu, add panel) is open.
  function syncDetailsAria() {
    document.querySelectorAll("details").forEach((details) => {
      const summary = details.querySelector("summary");
      if (summary) summary.setAttribute("aria-expanded", String(details.open));
    });
  }
  syncDetailsAria();

  // Celebration can be turned off from the sidebar (localStorage, on by default).
  function celebrationDisabled() {
    try {
      return localStorage.getItem("mirador.confetti") === "false";
    } catch {
      return false;
    }
  }

  // Burst of beer glasses and confetti when a case gets completed.
  // Decoration only: pointer-events off, aria-hidden, skipped under reduced
  // motion, and removed as soon as the last particle lands.
  function celebrateCompletion(anchor) {
    if (window.matchMedia("(prefers-reduced-motion: reduce)").matches) return;
    if (celebrationDisabled()) return;
    const rect = anchor.getBoundingClientRect();
    const x = rect.left + rect.width / 2;
    const y = rect.top + rect.height / 2;
    const layer = document.createElement("div");
    layer.setAttribute("aria-hidden", "true");
    Object.assign(layer.style, {
      position: "fixed",
      inset: "0",
      overflow: "hidden",
      pointerEvents: "none",
      zIndex: "9999",
    });
    document.body.append(layer);

    const colors = ["#f5a623", "#ff5d73", "#4cc9f0", "#7ee787", "#c792ea", "#ffd166"];
    const flights = [];
    const fly = (el, spread, duration) => {
      const angle = -Math.PI / 2 + (Math.random() - 0.5) * spread;
      const distance = 150 + Math.random() * 280;
      const dx = Math.cos(angle) * distance;
      // Extra downward travel gives the pieces a gravity arc.
      const dy = Math.sin(angle) * distance + 160 + Math.random() * 120;
      const rotate = (Math.random() - 0.5) * 1080;
      flights.push(
        el.animate(
          [
            { transform: "translate(-50%, -50%) scale(.4) rotate(0deg)", opacity: 0 },
            {
              transform: `translate(calc(-50% + ${dx * 0.55}px), calc(-50% + ${dy * 0.45}px)) scale(1) rotate(${rotate * 0.45}deg)`,
              opacity: 1,
              offset: 0.25,
            },
            {
              transform: `translate(calc(-50% + ${dx}px), calc(-50% + ${dy}px)) scale(1) rotate(${rotate}deg)`,
              opacity: 0,
            },
          ],
          {
            duration,
            delay: Math.random() * 260,
            easing: "cubic-bezier(.18,.72,.32,1)",
            fill: "both",
          }
        ).finished
      );
    };

    for (let i = 0; i < 56; i += 1) {
      const piece = document.createElement("span");
      const size = 7 + Math.random() * 9;
      Object.assign(piece.style, {
        position: "absolute",
        left: `${x}px`,
        top: `${y}px`,
        width: `${size}px`,
        height: `${size * (Math.random() < 0.5 ? 1 : 1.8)}px`,
        background: colors[i % colors.length],
        borderRadius: Math.random() < 0.3 ? "50%" : "1px",
        willChange: "transform, opacity",
      });
      layer.append(piece);
      fly(piece, Math.PI * 1.9, 1600 + Math.random() * 1100);
    }
    for (let i = 0; i < 30; i += 1) {
      const glass = document.createElement("span");
      glass.textContent = Math.random() < 0.75 ? "🍻" : "🍺";
      Object.assign(glass.style, {
        position: "absolute",
        left: `${x}px`,
        top: `${y}px`,
        fontSize: `${28 + Math.random() * 26}px`,
        lineHeight: "1",
        willChange: "transform, opacity",
      });
      layer.append(glass);
      fly(glass, Math.PI * 1.5, 1800 + Math.random() * 900);
    }

    Promise.allSettled(flights).then(() => layer.remove());
  }

  // Complete/uncomplete. Delegated so cases rendered later (e.g. inside the
  // account details panel) work too.
  document.addEventListener("click", async (event) => {
    const checkbox = event.target.closest("[data-toggle-case]");
    if (!checkbox) return;
    const caseId = checkbox.dataset.toggleCase;
    const newCompleted = checkbox.getAttribute("aria-checked") !== "true";
    const oldCompleted = !newCompleted;
    checkbox.disabled = true;
    try {
      await api("PUT", `/api/v1/cases/${caseId}`, { completed: newCompleted });
      if (newCompleted) celebrateCompletion(checkbox);
      reloadPreservingPanel();
      toast(newCompleted ? "Marked complete" : "Reopened", false, {
        undoLabel: "Undo",
        undoAction: async () => {
          await api("PUT", `/api/v1/cases/${caseId}`, { completed: oldCompleted });
          toast("Undone");
          reloadPreservingPanel();
        },
      });
    } catch (error) {
      checkbox.setAttribute("aria-checked", oldCompleted);
      checkbox.disabled = false;
      toast(error.message, true);
    }
  });

  // Trash, restore, permanent delete. Delegated so rows rendered later
  // (e.g. cases inside the account details panel) work too.
  document.addEventListener("click", async (event) => {
    const button = event.target.closest("[data-delete]");
    if (!button) return;
    // Tags are deleted permanently; categories, accounts, and cases go to
    // the trash first.
    const permanent = button.dataset.delete.startsWith("/api/v1/tags/");
    if (permanent && !window.confirm("Delete this tag permanently? Accounts using it will lose the tag.")) return;
    try {
      await api("DELETE", button.dataset.delete);
      // Extract resource type and ID for undo support (cases, accounts, categories).
      const match = button.dataset.delete.match(/\/api\/v1\/(cases|accounts|categories)\/(\d+)/);
      const resourceType = match?.[1];
      const resourceId = match?.[2];
      if (!permanent && resourceType && resourceId) {
        toast("Archived", false, {
          undoLabel: "Undo",
          undoAction: async () => {
            // Undoing an archive restores children too, matching the archive
            // cascade (accounts + cases; categories + accounts + cases).
            const withChildren = (resourceType === "accounts" || resourceType === "categories")
              ? "?with_children=1"
              : "";
            await api("POST", `/api/v1/${resourceType}/${resourceId}/restore${withChildren}`, {});
            toast("Restored");
            reloadPreservingPanel();
          },
        });
      } else {
        toast(permanent ? "Tag deleted" : "Archived");
      }
      // If this was a case delete (archive), re-render the account's case list
      // instead of a full reload, whether the case drawer was open or not.
      if (!permanent && button.dataset.delete.startsWith("/api/v1/cases/")) {
        // Get accountId from the case row (works from both panel and drawer)
        const caseRow = button.closest(".case-row");
        const accountId = caseRow?.dataset.accountId || caseDrawer.dataset.accountId || "";
        if (caseDrawer.open) {
          closeDrawer(caseDrawer);
          // The archived case must not be restored by the in-place refresh;
          // the close event fires too late to clear panelView in time.
          panelView = null;
        }
        if (accountDrawer.open && accountId) {
          const showDoneCheckbox = document.querySelector("input[name='show_done'][type='checkbox']");
          const showDone = showDoneCheckbox ? showDoneCheckbox.checked : false;
          await renderAccountCases(accountId, showDone);
          panelView = { type: "account", accountId };
        } else {
          // Cases page (e.g. the no-due-date list): no account panel is open,
          // so refresh the list in place to drop the archived row.
          reloadPreservingPanel();
        }
      } else {
        // The deleted record may be the one open in a drawer; never try to
        // restore a panel that no longer exists.
        if (button.dataset.delete.startsWith("/api/v1/accounts/")) {
          if (caseDrawer.open) closeDrawer(caseDrawer);
          if (accountDrawer.open) closeDrawer(accountDrawer);
          panelView = null;
        }
        reloadPreservingPanel();
      }
    } catch (error) {
      toast(error.message, true);
    }
  });

  // Duplicate a case, keeping its ticket, details and SFDC case. Notes and
  // due date are not copied. The copy is open and lands in the no-date
  // section.
  document.addEventListener("click", async (event) => {
    const button = event.target.closest("[data-duplicate-case]");
    if (!button) return;
    event.preventDefault();
    try {
      const newCase = await api("POST", `/api/v1/cases/${button.dataset.duplicateCase}/duplicate`);
      toast("Case duplicated");
      // Refresh the account's case list and open the new case directly.
      if (accountDrawer.open) {
        const showDoneEl = document.querySelector("[data-toggle-show-done]");
        const showDone = showDoneEl ? showDoneEl.getAttribute("aria-checked") === "true" : false;
        await renderAccountCases(newCase.account_id, showDone);
      }
      openCaseDetails(newCase.id, newCase.account_id, "accounts");
    } catch (error) {
      toast(error.message, true);
    }
  });

  // SFDC action handlers for case drawer
  document.addEventListener("click", async (event) => {
    const internalPostBtn = event.target.closest("[data-sfdc-internal-post]");
    if (internalPostBtn) {
      event.preventDefault();
      const caseId = internalPostBtn.dataset.caseId;
      const internalPost = prompt("Enter internal post for SFDC Case:");
      if (!internalPost || !internalPost.trim()) return;
      try {
        await api("POST", `/api/v1/cases/${caseId}/sfdc-internal-post`, { internal_post: internalPost.trim() });
        toast("Internal post added to SFDC Case");
      } catch (error) {
        toast(error.message, true);
      }
      return;
    }

    const completeBtn = event.target.closest("[data-sfdc-complete]");
    if (completeBtn) {
      event.preventDefault();
      if (!window.confirm("Mark SFDC Case as Completed? This will also mark the local case as completed.")) return;
      const caseId = completeBtn.dataset.caseId;
      try {
        await api("POST", `/api/v1/cases/${caseId}/sfdc-complete`, {});
        toast("SFDC Case marked as Completed");
        reloadPreservingPanel();
      } catch (error) {
        toast(error.message, true);
      }
      return;
    }

    const rejectBtn = event.target.closest("[data-sfdc-reject]");
    if (rejectBtn) {
      event.preventDefault();
      const caseId = rejectBtn.dataset.caseId;
      const reason = prompt("Enter rejection reason:");
      if (!reason || !reason.trim()) return;
      try {
        await api("POST", `/api/v1/cases/${caseId}/sfdc-reject`, { reason: reason.trim() });
        toast("SFDC Case rejected; case marked completed");
        reloadPreservingPanel();
      } catch (error) {
        toast(error.message, true);
      }
      return;
    }
  });

  // Delegated so the archive buttons still work after an in-place refresh.
  document.addEventListener("click", async (event) => {
    const purgeButton = event.target.closest("[data-purge]");
    if (purgeButton) {
      if (!window.confirm("Delete permanently? This cannot be undone.")) return;
      try {
        await api("DELETE", purgeButton.dataset.purge);
        toast("Deleted permanently");
        reloadPreservingPanel();
      } catch (error) {
        toast(error.message, true);
      }
      return;
    }

    const restoreButton = event.target.closest("[data-restore-json]");
    if (!restoreButton) return;
    try {
      const body = JSON.parse(restoreButton.dataset.restoreJson);
      await api("POST", "/api/v1/archives/restore", body);
      toast("Restored");
      reloadPreservingPanel();
    } catch (error) {
      toast(error.message, true);
    }
  });

  // API keys: create a new key.
  const apiKeyForm = document.getElementById("api-key-form");
  if (apiKeyForm) {
    apiKeyForm.addEventListener("submit", async (event) => {
      event.preventDefault();
      const formData = new FormData(apiKeyForm);
      const name = formData.get("name");
      if (!name) return;
      try {
        const result = await api("POST", "/api/v1/api-keys", { name });
        const shown = document.getElementById("new-key-shown");
        const valueEl = document.getElementById("new-key-value");
        if (shown && valueEl) {
          valueEl.textContent = result.key;
          shown.hidden = false;
          shown.scrollIntoView({ behavior: "smooth" });
        }
        apiKeyForm.reset();
        toast("API key created — copy it now");
      } catch (error) {
        toast(error.message, true);
      }
    });
  }

  // API keys: revoke a key.
  document.addEventListener("click", async (event) => {
    const button = event.target.closest("[data-delete-key]");
    if (!button) return;
    if (!window.confirm("Revoke this API key? It will stop working immediately.")) return;
    try {
      await api("DELETE", `/api/v1/api-keys/${button.dataset.id}`);
      toast("API key revoked");
      reloadPreservingPanel();
    } catch (error) {
      toast(error.message, true);
    }
  });

  // API keys: copy the revealed key to clipboard.
  document.addEventListener("click", (event) => {
    const button = event.target.closest("[data-copy-key]");
    if (!button) return;
    const valueEl = document.getElementById("new-key-value");
    if (!valueEl) return;
    navigator.clipboard.writeText(valueEl.textContent).then(() => {
      const old = button.textContent;
      button.textContent = "Copied!";
      setTimeout(() => { button.textContent = old; }, 1200);
    });
  });

  // Edit dialogs. Delegated so the buttons keep working after an in-place
  // <main> refresh replaces their elements.
  document.addEventListener("click", (event) => {
    const button = event.target.closest("[data-edit-category]");
    if (!button) return;
    const dialog = document.getElementById("category-dialog");
    const form = dialog.querySelector("form");
    form.elements.id.value = button.dataset.id;
    form.elements.name.value = button.dataset.name || "";
    form.elements.color.value = button.dataset.color || "#6b7280";
    form.elements.expanded.checked = button.dataset.expanded === "1";
    dialog.showModal();
  });

  document.addEventListener("click", (event) => {
    const button = event.target.closest("[data-edit-tag]");
    if (!button) return;
    const dialog = document.getElementById("tag-dialog");
    const form = dialog.querySelector("form");
    form.elements.id.value = button.dataset.id;
    form.elements.name.value = button.dataset.name || "";
    form.elements.color.value = button.dataset.color || "#6b7280";
    dialog.showModal();
  });

  document.addEventListener("click", (event) => {
    const button = event.target.closest("[data-edit-account]");
    if (!button) return;
    const dialog = document.getElementById("account-dialog");
      const form = dialog.querySelector("form");
      form.elements.id.value = button.dataset.id;
      form.elements.category_id.value = button.dataset.categoryId || "";
      form.elements.name.value = button.dataset.name || "";
      const urlFields = ["sfdc", "subdomain", "csm_link", "ae_link", "chatapp_channel"];
      const displayNames = { csm_link: button.dataset.csmName || "", ae_link: button.dataset.aeName || "" };
      urlFields.forEach((field) => {
        const div = form.querySelector(`[data-field="${field}"]`);
        const hidden = form.elements[field];
        const value = button.dataset[field] || "";
        if (div) div.innerHTML = renderUrlFieldValue(field, value, displayNames[field] || "");
        if (hidden) hidden.value = value;
      });
      if (form.elements.csm_name) form.elements.csm_name.value = button.dataset.csmName || "";
      if (form.elements.ae_name) form.elements.ae_name.value = button.dataset.aeName || "";
      if (form.elements.arr) form.elements.arr.value = button.dataset.arr || "";
      if (form.elements.churn_risk) form.elements.churn_risk.value = button.dataset.churn_risk || "";
      setFormRichField(form, "details", button.dataset.details);
      const tagIDs = (button.dataset.tagIds || "").split(",").filter(Boolean);
      form.querySelectorAll('input[name="tag_ids"]').forEach((checkbox) => {
        checkbox.checked = tagIDs.includes(checkbox.value);
      });
    dialog.showModal();
  });

  // Account details panel (right side): open on account name click.
  function dueLabel(dueDate) {
    if (!dueDate) return "—";
    const t = new Date(dueDate + "T00:00:00");
    const today = new Date();
    today.setHours(0, 0, 0, 0);
    const tomorrow = new Date(today);
    tomorrow.setDate(tomorrow.getDate() + 1);
    const yesterday = new Date(today);
    yesterday.setDate(yesterday.getDate() - 1);
    if (t.getTime() === today.getTime()) return "Today";
    if (t.getTime() === tomorrow.getTime()) return "Tomorrow";
    if (t.getTime() === yesterday.getTime()) return "Yesterday";

    // Dates in the current Monday-Sunday week show the weekday name.
    const weekStart = new Date(today);
    weekStart.setDate(today.getDate() - ((today.getDay() + 6) % 7));
    const weekEnd = new Date(weekStart);
    weekEnd.setDate(weekStart.getDate() + 6);
    if (t >= weekStart && t <= weekEnd) {
      const weekdays = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];
      return weekdays[t.getDay()];
    }

    // Everything else is "day month"; include the year whenever the due date
    // is outside the current calendar year.
    const months = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
    let label = `${t.getDate()} ${months[t.getMonth()]}`;
    if (t.getFullYear() !== today.getFullYear()) label += ` ${t.getFullYear()}`;
    return label;
  }

  // Tracks what the details drawers are currently showing so a reload can
  // restore them. origin records where a case was opened from: the account
  // drawer on the Accounts page, or the plain Due date list on the Due date page.
  let panelView = null;

  function closeDrawer(dialog) {
    if (dialog && dialog.open) dialog.close();
  }

  function openAccountDetails(accountId) {
    closeDrawer(caseDrawer);
    panelView = { type: "account", accountId };
    selectCaseRow(null);
    // Non-modal so the page (and the account list) stays clickable while the
    // drawer is open; clicking another row switches the drawer contents.
    if (!accountDrawer.open) accountDrawer.show();

    const titleEl = document.getElementById("drawer-account-title");
    const aiEl = document.getElementById("drawer-account-ai");
    const actionsEl = document.getElementById("drawer-account-actions");
    const bodyEl = document.getElementById("drawer-account-body");
    titleEl.textContent = "Loading…";
    aiEl.hidden = true;

    // Re-select the account row since innerHTML swap removed the .selected class
    const accountRow = document.querySelector(`[data-account-id="${accountId}"]`);
    if (accountRow) accountRow.classList.add("selected");

    (async () => {
      try {
        const showDoneEl = document.querySelector("[data-toggle-show-done]");
        const showDone = showDoneEl ? showDoneEl.getAttribute("aria-checked") === "true" : false;
        const [account, cases] = await Promise.all([
          api("GET", `/api/v1/accounts/${accountId}`),
          api("GET", `/api/v1/cases?account_id=${encodeURIComponent(accountId)}${showDone ? "&include_done=1" : ""}`),
        ]);

        titleEl.textContent = account.name || "Account";
        titleEl.title = account.name || "Account";
        aiEl.hidden = !account.ai_updated_at;
        aiEl.textContent = account.ai_updated_at ? `AI · ${String(account.ai_updated_at).slice(0, 10)}` : "";
        aiEl.title = account.ai_updated_at ? `Last updated by AI: ${account.ai_updated_at}` : "";

        // Update the "Add case" button with the current account ID
        const addCaseBtn = bodyEl.querySelector("[data-add-case-from-panel]");
        if (addCaseBtn) addCaseBtn.dataset.accountId = String(account.id);

        const tagHtml = account.tags && account.tags.length
          ? account.tags.map((t) => `<span class="tag-chip" style="--tag-color: ${escapeHtml(t.color)}">${escapeHtml(t.name)}</span>`).join("")
          : "";
        document.getElementById("drawer-account-tags").innerHTML = tagHtml;

        actionsEl.innerHTML = `
          <button class="button ghost tiny archive" data-delete="/api/v1/accounts/${account.id}" title="Archive account">📦</button>
        `;
        // Fill the always-editable fields from the account record.
        accountRecord = account;
        bodyEl.querySelector('[data-account-field="category_id"]').value = String(account.category_id || "");
        const nameEl = bodyEl.querySelector('[data-account-field="name"]');
        // If SFDC is already a markdown link [text](url), use it as-is; otherwise wrap name+sfdc
        const nameValue = account.sfdc && account.sfdc.match(/^\[[^\]]*\]\([^)]*\)$/)
          ? account.sfdc
          : account.sfdc ? `[${account.name || account.sfdc}](${account.sfdc})` : (account.name || "");
        setRichField(nameEl, nameValue);
        setRichField(bodyEl.querySelector('[data-account-field="subdomain"]'), account.subdomain);
        bodyEl.querySelector('[data-account-field="csm_name"]').value = account.csm_name || "";
        bodyEl.querySelector('[data-account-field="csm_link"]').value = account.csm_link || "";
        bodyEl.querySelector('[data-account-field="ae_name"]').value = account.ae_name || "";
        bodyEl.querySelector('[data-account-field="ae_link"]').value = account.ae_link || "";
        renderPersonPreview("csm");
        renderPersonPreview("ae");
        setPersonEditing("csm", false);
        setPersonEditing("ae", false);
        setRichField(bodyEl.querySelector('[data-account-field="chatapp_channel"]'), account.chatapp_channel);
        bodyEl.querySelector('[data-account-field="arr"]').value = account.arr || "";
        bodyEl.querySelector('[data-account-field="renewal_date"]').value = account.renewal_date || "";
        setRichField(bodyEl.querySelector('[data-account-field="details"]'), account.details);
        bodyEl.querySelectorAll("[data-account-tag]").forEach((box) => {
          box.checked = (account.tags || []).some((tag) => String(tag.id) === box.dataset.accountTag);
        });
        bodyEl.querySelectorAll("[data-account-churn]").forEach((button) => {
          const pressed = button.dataset.accountChurn === ""
            ? account.churn_risk == null
            : String(account.churn_risk) === button.dataset.accountChurn;
          button.setAttribute("aria-pressed", String(pressed));
        });

        // Render the account's cases into the drawer's case list.
        const casesList = document.getElementById("drawer-account-cases");
        if (cases && cases.length) {
          casesList.innerHTML = `
            <ul class="case-list" data-case-list data-account-id="${account.id}">
              ${cases.map((t) => {
            const overdue = t.overdue ? `<span class="badge overdue-badge">⚠ Overdue</span>` : "";
            const done = t.completed ? `<span class="badge done">done</span>` : "";
            const overdueDays = t.overdue_days ? ` ${t.overdue_days}d` : "";
            return `<li class="case-row ${t.completed ? "done" : ""} ${t.overdue ? "overdue" : ""}"
                      data-case-id="${t.id}"
                      data-due-date="${t.due_date}"
                      data-sort-order="${t.sort_order}"
                      data-account-id="${t.account_id}"
                      draggable="true">
                      <span class="drag-handle" title="Drag to reorder or move to another day" aria-hidden="true">⋮⋮</span>
                      <span class="case-check-wrap ${t.completed ? "" : "case-check-empty"}" data-toggle-case="${t.id}" aria-label="Mark case complete or incomplete" role="checkbox" tabindex="0" aria-checked="${t.completed}" alt="${t.completed ? "Completed" : "Incomplete"}">
  <img src="/static/icons/tick.svg" class="case-check">
</span>
                      <div class="case-main">
                        <button type="button" class="case-title case-title-link" data-open-case-details data-id="${t.id}" data-account-id="${account.id}" draggable="true">${escapeHtml(t.title)}</button>
                        <span class="count">${t.notes_count || 0} ${t.notes_count === 1 ? "note" : "notes"}</span>
                        <div class="case-meta">
                          <span class="due">${dueLabel(t.due_date)}</span>
                          ${t.overdue ? `<span class="badge overdue-badge">⚠ Overdue${overdueDays}</span>` : ""}
                        </div>
                      </div>
                      <div class="case-actions">
                        <button class="button ghost tiny" type="button" data-duplicate-case="${t.id}" title="Duplicate case">📄</button>
                        <button class="button ghost tiny archive" type="button" data-delete="/api/v1/cases/${t.id}" title="Archive case">📦</button>
                      </div>
                    </li>`;
          }).join("")
            }
            </ul>
          `;
        } else {
          casesList.innerHTML = '<p class="muted empty-inline">No cases.</p>';
        }
        setupCaseDrag(casesList);
      } catch (error) {
        bodyEl.innerHTML = `<p class="muted">Error loading account: ${escapeHtml(error.message)}</p>`;
      }
    })();
  }

  // Re-render the account's case list without a full page reload.
  // Returns the fetched cases array (or null on error).
  async function renderAccountCases(accountId, showDone = false) {
    const casesList = document.getElementById("drawer-account-cases");
    if (!casesList) return null;
    try {
      const cases = await api("GET", `/api/v1/cases?account_id=${encodeURIComponent(accountId)}${showDone ? "&include_done=1" : ""}`);
      if (cases && cases.length) {
        casesList.innerHTML = `
          <ul class="case-list" data-case-list data-account-id="${accountId}">
            ${cases.map((t) => {
              const overdue = t.overdue ? `<span class="badge overdue-badge">⚠ Overdue</span>` : "";
              const done = t.completed ? `<span class="badge done">done</span>` : "";
              const overdueDays = t.overdue_days ? ` ${t.overdue_days}d` : "";
              return `<li class="case-row ${t.completed ? "done" : ""} ${t.overdue ? "overdue" : ""}"
                        data-case-id="${t.id}"
                        data-due-date="${t.due_date}"
                        data-sort-order="${t.sort_order}"
                        data-account-id="${t.account_id}"
                        draggable="true">
                        <span class="drag-handle" title="Drag to reorder or move to another day" aria-hidden="true">⋮⋮</span>
                        <span class="case-check-wrap ${t.completed ? "" : "case-check-empty"}" data-toggle-case="${t.id}" aria-label="Mark case complete or incomplete" role="checkbox" tabindex="0" aria-checked="${t.completed}" alt="${t.completed ? "Completed" : "Incomplete"}">
  <img src="/static/icons/tick.svg" class="case-check">
</span>
                        <div class="case-main">
                          <button type="button" class="case-title case-title-link" data-open-case-details data-id="${t.id}" data-account-id="${accountId}" draggable="true">${escapeHtml(t.title)}</button>
                          <span class="count">${t.notes_count || 0} ${t.notes_count === 1 ? "note" : "notes"}</span>
                          <div class="case-meta">
                            <span class="due">${dueLabel(t.due_date)}</span>
                            ${t.overdue ? `<span class="badge overdue-badge">⚠ Overdue${overdueDays}</span>` : ""}
                          </div>
                        </div>
                        <div class="case-actions">
                          <button class="button ghost tiny" type="button" data-duplicate-case="${t.id}" title="Duplicate case">📄</button>
                          <button class="button ghost tiny archive" type="button" data-delete="/api/v1/cases/${t.id}" title="Archive case">📦</button>
                        </div>
                      </li>`;
            }).join("")}
          </ul>
        `;
      } else {
        casesList.innerHTML = '<p class="muted empty-inline">No cases.</p>';
      }
      setupCaseDrag(casesList);
      return cases;
    } catch (error) {
      casesList.innerHTML = `<p class="muted">Error loading cases: ${escapeHtml(error.message)}</p>`;
      return null;
    }
  }

  // openCaseDetails replaces the account details in the right split pane with
  // the case's details. origin records where the case was opened from so the
  // back button can return there: the account details on the Accounts page, or
  // the plain Due date list on the Due date page.
  function openCaseDetails(caseId, accountId, origin = "accounts") {
    panelView = { type: "case", caseId, accountId, origin };
    caseDrawer.dataset.accountId = accountId || "";
    if (!caseDrawer.open) caseDrawer.show();
    selectCaseRow(caseId);

    const titleEl = document.getElementById("drawer-case-title");
    const actionsEl = document.getElementById("drawer-case-actions");
    const bodyEl = document.getElementById("drawer-case-body");
    titleEl.textContent = "Loading…";

    (async () => {
      try {
        // Fetch case and notes first, then account (using accountId parameter)
        const [caseData, notes] = await Promise.all([
          api("GET", `/api/v1/cases/${caseId}`),
          api("GET", `/api/v1/cases/${caseId}/notes`),
        ]);
        const account = await api("GET", `/api/v1/accounts/${accountId || caseData.account_id}`).catch(() => null);

        titleEl.textContent = caseData.title || "Case";
        titleEl.title = caseData.title || "Case";

        const notesHtml = Array.isArray(notes) && notes.length
          ? notes.map((n) => renderPanelNote(n)).join("")
          : '<p class="muted empty-inline">No notes yet.</p>';

        const status = caseData.completed ? "Done" : (caseData.overdue ? "Overdue" : "Open");

        // Show the SFDC actions only when a Case ID can actually be resolved:
        // the case's own field, a Case link in the ticket or details, or the
        // account's SFDC field.
        const caseIDPattern = /\b500[A-Za-z0-9]{12,15}\b/;
        const hasSFDC = [caseData.sfdc_case_id, caseData.ticket, caseData.details, account && account.sfdc]
          .some((value) => value && caseIDPattern.test(value));
        let sfdcActions = "";
        if (hasSFDC) {
          sfdcActions = `
            <button class="button ghost tiny" type="button" data-sfdc-internal-post data-case-id="${caseData.id}" title="Add internal post to SFDC Case">📝 Internal Post</button>
            <button class="button ghost tiny" type="button" data-sfdc-complete data-case-id="${caseData.id}" title="Mark SFDC Case as Completed">✅ Complete</button>
            <button class="button ghost tiny" type="button" data-sfdc-reject data-case-id="${caseData.id}" title="Reject SFDC Case">❌ Reject</button>
          `;
        }
        actionsEl.innerHTML = `
          ${sfdcActions}
          <button class="button ghost tiny" type="button" data-duplicate-case="${caseData.id}" title="Duplicate case">📄</button>
          <button class="button ghost tiny archive" type="button" data-delete="/api/v1/cases/${caseData.id}" title="Archive case">📦</button>
        `;

        // Fill the always-editable case fields from the case record.
        caseRecord = caseData;
        const titleInput = bodyEl.querySelector('[data-case-field="title"]');
        const dueDateInput = bodyEl.querySelector('[data-case-field="due_date"]');
        const completedInput = bodyEl.querySelector('[data-case-field="completed"]');
        const ticketInput = bodyEl.querySelector('[data-case-field="ticket"]');
        const detailsInput = bodyEl.querySelector('[data-case-field="details"]');
        if (!titleInput || !dueDateInput || !completedInput || !ticketInput || !detailsInput) {
          throw new Error("Case form fields not found in drawer");
        }
        titleInput.value = caseData.title || "";
        dueDateInput.value = caseData.due_date || "";
        completedInput.setAttribute("aria-checked", Boolean(caseData.completed));
        completedInput.setAttribute("alt", caseData.completed ? "Completed" : "Incomplete");
        completedInput.classList.toggle("case-check-empty", !caseData.completed);
        setRichField(ticketInput, caseData.ticket);
        setRichField(detailsInput, caseData.details);
        document.getElementById("drawer-case-note-form").dataset.caseId = caseData.id;
        document.getElementById("drawer-case-notes").dataset.caseId = caseData.id;

        const countEl = document.getElementById("drawer-case-notes-count");
        countEl.textContent = `Notes (${Array.isArray(notes) ? notes.length : 0})`;
        document.getElementById("drawer-case-notes").innerHTML = notesHtml;

        let accountInfoHtml = "";
        try {
          const account = await api("GET", `/api/v1/accounts/${caseData.account_id}`);
          const nameLink = account.name
            ? `<div class="details-name"><button type="button" class="account-name-link" data-open-account-details data-id="${account.id}">${escapeHtml(account.name)}</button></div>`
            : "";
          // Subdomain shown right below account name as its own row.
          const subdomainHtml = account.subdomain ? renderLink(account.subdomain) : "";
          // CSM/AE/ChatApp grouped together.
          const csmHtml = account.csm_link
            ? `<a href="${escapeHtml(account.csm_link)}" target="_blank" rel="noopener noreferrer">${escapeHtml(account.csm_name || account.csm_link)}</a>`
            : (account.csm_name ? escapeHtml(account.csm_name) : "Not set");
          const aeHtml = account.ae_link
            ? `<a href="${escapeHtml(account.ae_link)}" target="_blank" rel="noopener noreferrer">${escapeHtml(account.ae_name || account.ae_link)}</a>`
            : (account.ae_name ? escapeHtml(account.ae_name) : "Not set");
          const chatappHtml = account.chatapp_channel ? renderLink(account.chatapp_channel) : "";
          accountInfoHtml = `
            ${nameLink}
            ${subdomainHtml ? `<div class="details-row"><dt>Subdomain</dt><dd>${subdomainHtml}</dd></div>` : ""}
            ${csmHtml || aeHtml || chatappHtml ? `<div class="details-pair">
              ${csmHtml ? `<div class="details-row"><dt>CSM</dt><dd>${csmHtml}</dd></div>` : ""}
              ${aeHtml ? `<div class="details-row"><dt>AE</dt><dd>${aeHtml}</dd></div>` : ""}
              ${chatappHtml ? `<div class="details-row"><dt>ChatApp channel</dt><dd>${chatappHtml}</dd></div>` : ""}
            </div>` : ""}
          `;
        } catch (e) {
          // Account fetch failed - silently skip account info
        }
        document.getElementById("drawer-case-account-info").innerHTML = accountInfoHtml;
      } catch (error) {
        bodyEl.innerHTML = `<p class="muted">Error loading case: ${escapeHtml(error.message)}</p>`;
      }
    })();
  }

  // Closing a drawer restores the underlying state. A case drawer closing
  // reveals the account drawer underneath; closing the account clears
  // selection and returns focus to the row (native dialog behaviour).
  caseDrawer.addEventListener("close", () => {
    if (accountDrawer.open) {
      panelView = { type: "account", accountId: caseDrawer.dataset.accountId || "" };
      return;
    }
    panelView = null;
    selectCaseRow(null);
  });

  accountDrawer.addEventListener("close", () => {
    panelView = null;
    selectCaseRow(null);
    document.querySelectorAll(".account-row.selected").forEach((row) => row.classList.remove("selected"));
  });

  // Restore a previously open drawer after a reload. When a case was opened
  // from an account, open the account drawer first so the case drawer stacks
  // on top of it.
  function restorePanelView(view) {
    if (!view) return;
    if (view.type === "case") {
      if (view.origin === "accounts" && view.accountId) openAccountDetails(view.accountId);
      openCaseDetails(view.caseId, view.accountId, view.origin);
    } else {
      openAccountDetails(view.accountId);
    }
  }

  // Clicking anywhere on an account row opens its details. Clicks that land
  // on other interactive controls are left alone, and a click that follows a
  // drag or text selection is ignored so drag-and-drop keeps working.
  let accountPointerStart = null;

  function toggleAccountDetails(row) {
    const accountId = row.dataset.accountId;
    if (!accountId) return;
    const wasSelected = row.classList.contains("selected");
    // While viewing one of this account's cases, clicking its row returns
    // to the account details instead of closing the panel.
    if (wasSelected && panelView?.type === "case" && String(panelView.accountId) === String(accountId)) {
      openAccountDetails(accountId);
      return;
    }
    document.querySelectorAll(".account-row.selected").forEach((r) => {
      r.classList.remove("selected");
    });
    if (wasSelected) {
      // Clicking the same account again closes the drawer.
      closeDrawer(accountDrawer);
      panelView = null;
      return;
    }
    row.classList.add("selected");
    openAccountDetails(accountId);
  }

  // Delegated listeners so they survive innerHTML replacement of <main>.
  document.addEventListener("mousedown", (event) => {
    if (event.button !== 0) return;
    const row = event.target.closest(".account-row");
    if (!row) return;
    accountPointerStart = { x: event.clientX, y: event.clientY };
  });
  document.addEventListener("click", (event) => {
    const row = event.target.closest(".account-row");
    if (!row) return;
    if (event.target.closest("a, input, select, textarea, label")) return;
    const button = event.target.closest("button");
    if (button && !button.matches("[data-open-account-details]")) return;
    // Treat a pointer that moved between mousedown and click as a drag or
    // text selection, not as a click on the row.
    if (accountPointerStart) {
      const dx = Math.abs(event.clientX - accountPointerStart.x);
      const dy = Math.abs(event.clientY - accountPointerStart.y);
      accountPointerStart = null;
      if (dx > 4 || dy > 4) return;
    }
    event.preventDefault();
    toggleAccountDetails(row);
  });

  // Clicking the account name link inside the case drawer's Account section
  // opens that account's details drawer. These buttons are not inside an
  // .account-row in the list, so the row handler above doesn't catch them.
  document.addEventListener("click", (event) => {
    const button = event.target.closest("[data-open-account-details]");
    if (!button) return;
    if (button.closest(".account-row")) return; // handled by the row handler above
    event.preventDefault();
    event.stopPropagation();
    openAccountDetails(button.dataset.id);
  });

  // Close the topmost drawer with Escape. Drawers are non-modal so the page
  // stays clickable; when another modal dialog is open let it handle Escape.
  document.addEventListener("keydown", (event) => {
    if (event.key !== "Escape") return;
    if (document.querySelector("dialog:modal")) return;
    if (caseDrawer.open) closeDrawer(caseDrawer);
    else if (accountDrawer.open) closeDrawer(accountDrawer);
  });

  // Close any open drawer. The close event listeners restore panelView so
  // closing the case drawer reveals the account drawer underneath.
  document.addEventListener("click", (event) => {
    const button = event.target.closest("[data-close-drawer]");
    if (!button) return;
    event.preventDefault();
    event.stopPropagation();
    closeDrawer(button.closest("dialog"));
  });

  // Drawers are non-modal so the page stays clickable while they are open.
  // Clicking outside retracts them — unless the click lands inside a drawer
  // or on an account row / case title link that switches the drawer's
  // contents instead.
  document.addEventListener("click", (event) => {
    if (!accountDrawer?.open && !caseDrawer?.open) return;
    const path = event.composedPath();
    if (path.includes(accountDrawer) || path.includes(caseDrawer)) return;
    if (event.target.closest(".account-row, .case-row, [data-open-case-details]")) return;
    closeDrawer(caseDrawer);
    closeDrawer(accountDrawer);
  });

  // Mirrors the account row selection: the case whose details are open gets a
  // .selected highlight in the Due date list (including after a drag reload).
  function selectCaseRow(caseId) {
    document.querySelectorAll(".case-row.selected").forEach((row) => {
      row.classList.remove("selected");
    });
    // Calendar chips carry data-id instead of a .case-row wrapper; highlight
    // them with the same selected state so the open case is visible there too.
    document.querySelectorAll(".cal-case.selected").forEach((chip) => {
      chip.classList.remove("selected");
    });
    if (!caseId) return;
    document.querySelector(`.case-row[data-case-id="${caseId}"]`)?.classList.add("selected");
    document.querySelector(`.cal-case[data-id="${caseId}"]`)?.classList.add("selected");
  }

  // Case titles rendered directly on a page (the Due date list) open the same
  // details panel as case titles inside the account details. Clicking the open
  // case's title again closes the panel, matching the account row behavior.
  function toggleCaseDetails(caseId, accountId) {
    const row = document.querySelector(`.case-row[data-case-id="${caseId}"]`);
    const sameCaseOpen = caseDrawer.open && row && row.classList.contains("selected");
    if (sameCaseOpen) {
      closeDrawer(caseDrawer);
      panelView = null;
      selectCaseRow(null);
      return;
    }
    openCaseDetails(caseId, accountId, "cases");
  }

  // Delegated so case rows rendered by an in-place refresh still open.
  document.addEventListener("click", (event) => {
    const button = event.target.closest("[data-open-case-details]");
    if (!button) return;
    if (button.closest("#account-drawer, #case-drawer")) return;
    event.preventDefault();
    event.stopImmediatePropagation();
    // Clicking the same case again closes the drawer, matching account row
    // behaviour. Case rows carry a .selected class; calendar case buttons
    // have no row wrapper, so fall back to panelView (which openCaseDetails
    // always sets) for those.
    const row = button.closest(".case-row");
    const sameCaseOpen = caseDrawer.open
      && panelView?.type === "case"
      && String(panelView.caseId) === String(button.dataset.id)
      && (row ? row.classList.contains("selected") : true);
    if (sameCaseOpen) {
      closeDrawer(caseDrawer);
      panelView = null;
      selectCaseRow(null);
      return;
    }
    openCaseDetails(button.dataset.id, button.dataset.accountId, "cases");
  });

  // Clicking anywhere else on a due-date case row opens the same details.
  // Interactive controls and the drag handle keep their own behavior, and a
  // pointer that moved between mousedown and click is treated as a drag or
  // text selection, not as a row click.
  // Delegated listeners so they survive innerHTML replacement of <main>.
  document.addEventListener("mousedown", (event) => {
    if (event.button !== 0) return;
    const row = event.target.closest(".case-row");
    if (!row) return;
    row._pointerStart = { x: event.clientX, y: event.clientY };
  });
  document.addEventListener("click", (event) => {
    const row = event.target.closest(".case-row");
    if (!row) return;
    if (event.target.closest("a, input, select, textarea, label, .drag-handle, button")) return;
    const button = event.target.closest("button");
    const openButton = row.querySelector("[data-open-case-details]");
    // Drawer rows are owned by the panel handler below; handling them here too
    // opened the case then immediately toggled it closed.
    if (!openButton || openButton.closest("#case-drawer, #account-drawer")) return;
    if (button && button !== openButton) return;
    const pointerStart = row._pointerStart;
    if (pointerStart) {
      const dx = Math.abs(event.clientX - pointerStart.x);
      const dy = Math.abs(event.clientY - pointerStart.y);
      row._pointerStart = null;
      if (dx > 4 || dy > 4) return;
    }
    event.preventDefault();
    toggleCaseDetails(openButton.dataset.id, openButton.dataset.accountId);
  });

  // Panel action buttons: open case details, edit account, add case, add note
  // Delegated on document so listeners survive the panel being recreated by
  // in-place filter swaps (the panel lives inside <main>, whose innerHTML is
  // swapped when filters change).
  let panelPointerStart = null;
  document.addEventListener("mousedown", (event) => {
    if (!event.target.closest("#account-drawer, #case-drawer")) return;
    if (event.button !== 0) return;
    panelPointerStart = { x: event.clientX, y: event.clientY };
  });

  document.addEventListener("click", (event) => {
    if (!event.target.closest("#account-drawer, #case-drawer")) return;
    const openCaseBtn = event.target.closest("[data-open-case-details]");
    const addCaseBtn = event.target.closest("[data-add-case-from-panel]");
    const closeCaseBtn = event.target.closest("[data-close-panel-case]");
    const addNoteBtn = event.target.closest("[data-add-note-from-panel]");
    const closeNoteBtn = event.target.closest("[data-close-panel-note]");

    if (addNoteBtn) {
      event.preventDefault();
      const noteForm = document.getElementById("drawer-case-note-form");
      if (noteForm) {
        noteForm.hidden = false;
        noteForm.querySelector('[contenteditable="true"]')?.focus();
        noteForm.scrollIntoView({ behavior: "smooth" });
      }
      return;
    }

    if (closeNoteBtn) {
      event.preventDefault();
      const noteForm = document.getElementById("drawer-case-note-form");
      if (noteForm) noteForm.hidden = true;
      return;
    }

    // Clicking anywhere on a panel case row opens the case, matching the Due
    // date rows. Controls and the drag handle keep their own behavior, and a
    // pointer that moved between mousedown and click is a drag, not a click.
    if (!openCaseBtn) {
      const row = event.target.closest(".case-row");
      const rowButton = row?.querySelector("[data-open-case-details]");
      if (rowButton && !event.target.closest("a, input, select, textarea, label, .drag-handle, button")) {
        if (panelPointerStart) {
          const dx = Math.abs(event.clientX - panelPointerStart.x);
          const dy = Math.abs(event.clientY - panelPointerStart.y);
          panelPointerStart = null;
          if (dx > 4 || dy > 4) return;
        }
        event.preventDefault();
        // Clicking the same case again closes the drawer.
        if (caseDrawer.open && row && row.classList.contains("selected")) {
          closeDrawer(caseDrawer);
          panelView = null;
          selectCaseRow(null);
          return;
        }
        openCaseDetails(rowButton.dataset.id, rowButton.dataset.accountId, "accounts");
        return;
      }
    }

    if (openCaseBtn) {
      event.preventDefault();
      event.stopPropagation();
      // Clicking the same case again closes the drawer.
      if (panelView?.type === "case" && String(panelView.caseId) === String(openCaseBtn.dataset.id)) {
        closeDrawer(caseDrawer);
        panelView = null;
        selectCaseRow(null);
        return;
      }
      openCaseDetails(openCaseBtn.dataset.id, openCaseBtn.dataset.accountId, "accounts");
      return;
    }

    if (closeCaseBtn) {
      event.preventDefault();
      const form = document.getElementById("drawer-account-case-form");
      if (form) form.hidden = true;
      return;
    }

    if (addCaseBtn) {
      event.preventDefault();
      const accountId = addCaseBtn.dataset.accountId;
      const drawerCases = document.getElementById("drawer-account-cases");
      let caseForm = drawerCases.querySelector("#drawer-account-case-form");
      if (!caseForm) {
        caseForm = document.createElement("div");
        caseForm.id = "drawer-account-case-form";
        caseForm.className = "panel-case-form";
        caseForm.innerHTML = `
          <h3>Add Case</h3>
          <form data-api="/api/v1/cases" data-method="POST" data-kind="case-create" data-account-id="${accountId}">
            <label>Title <input name="title" placeholder="Case name" required maxlength="300"></label>
            <label>Due date <input type="date" name="due_date"></label>
            <label>Ticket #
              <div class="url-field" contenteditable="true" data-field="ticket" data-rich aria-label="Ticket" placeholder="Ticket # (optional) — URLs and [text](url) become links"></div>
              <input type="hidden" name="ticket" value="">
            </label>
            <label>Details
              <div class="url-field notes-field" contenteditable="true" data-field="details" data-rich aria-label="Details" placeholder="Details (optional) — URLs and [text](url) become links"></div>
              <input type="hidden" name="details" value="">
            </label>
            <button type="button" class="button ghost" data-close-panel-case>Cancel</button>
            <button class="button small" type="submit">Add case</button>
          </form>
        `;
        drawerCases.appendChild(caseForm);
      }
      caseForm.hidden = false;
      caseForm.scrollIntoView({ behavior: "smooth" });
    }
  });

  async function openCaseEditDialog(button) {
    const dialog = document.getElementById("case-dialog");
    const form = dialog.querySelector("form");
    const notesList = document.getElementById("case-notes-list");
    form.elements.id.value = button.dataset.id;
    form.elements.title.value = button.dataset.title || "";
    setFormRichField(form, "ticket", button.dataset.ticket || "");
    form.elements.due_date.value = button.dataset.dueDate || "";
    setFormRichField(form, "details", button.dataset.details);
    form.elements.completed.checked = button.dataset.completed === "1";
    notesList.dataset.caseId = button.dataset.id;
    notesList.innerHTML = "";
    try {
      const notes = await api("GET", `/api/v1/cases/${button.dataset.id}/notes`);
      if (Array.isArray(notes) && notes.length) {
        notesList.innerHTML = notes.map((n) => renderCaseNote(n)).join("");
      } else {
        notesList.textContent = "No notes yet.";
      }
      // Add "Add note" button
      const addBtn = document.createElement("button");
      addBtn.type = "button";
      addBtn.className = "button ghost tiny case-add-note-btn";
      addBtn.textContent = "+ Add note";
      addBtn.addEventListener("click", async () => {
        const caseId = notesList.dataset.caseId || "";
        const newNote = prompt("Enter note:");
        if (!newNote?.trim()) return;
        try {
          const result = await api("POST", `/api/v1/cases/${caseId}/notes`, { note: newNote.trim() });
          // Remove "No notes yet." text if present
          notesList.querySelectorAll(".case-note").forEach(el => { });
          if (notesList.textContent === "No notes yet.") notesList.innerHTML = "";
          notesList.insertAdjacentHTML("beforeend", renderCaseNote(result));
          // Insert add button after the new note
          notesList.appendChild(addBtn);
          toast("Note added");
        } catch (error) {
          toast(error.message, true);
        }
      });
      notesList.appendChild(addBtn);
    } catch (error) {
      notesList.textContent = "Could not load notes.";
    }
    dialog.showModal();
  }

  // Delegated so case rows rendered inside the account details panel work too.
  document.addEventListener("click", (event) => {
    const button = event.target.closest("[data-edit-case]");
    if (!button) return;
    event.preventDefault();
    openCaseEditDialog(button);
  });

  // Note timestamps come from the server as UTC "YYYY-MM-DD HH:MM:SS".
  // Show them in local time as DD-MM-YYYY, HH:MM:SS (24h).
  function formatNoteTimestamp(value) {
    if (!value) return "";
    const date = new Date(value.replace(" ", "T") + "Z");
    if (Number.isNaN(date.getTime())) return value;
    const pad = (n) => String(n).padStart(2, "0");
    return pad(date.getDate()) + "-" + pad(date.getMonth() + 1) + "-" + date.getFullYear() +
      ", " + pad(date.getHours()) + ":" + pad(date.getMinutes()) + ":" + pad(date.getSeconds());
  }

  function renderCaseNote(n) {
    const created = formatNoteTimestamp(n.created_at);
    return `
      <div class="case-note" data-note-id="${n.id}">
        <div class="case-note-header">
          <div class="case-note-text" data-raw-note="${escapeAttr(n.note)}" title="Click to edit">${renderNote(n.note)}</div>
          <span class="case-note-time">${escapeHtml(created)}</span>
          <button class="button ghost tiny danger case-note-delete" data-delete-note title="Delete note" aria-label="Delete note">🗑️</button>
        </div>
        <div class="case-note-edit-hidden" hidden>
          <div class="url-field notes-field case-note-editor" contenteditable="true" data-rich aria-label="Edit note"></div>
        </div>
      </div>`;
  }

  // Notes inside the case details panel are read-only; adding a note uses the
  // panel's own inline form. Delete via hover button.
  function renderPanelNote(n) {
    return renderCaseNote(n);
  }

  // Live-edit notes: click the text to edit, blur to save. Delete via hover
  // button. Shared by the case edit dialog and the case details drawer.
  function wireEditableNoteList(notesList) {
    if (!notesList) return;

    notesList.addEventListener("click", (event) => {
      if (event.target.closest("a")) return;
      const textSpan = event.target.closest(".case-note-text");
      if (!textSpan) return;
      const noteEl = textSpan.closest(".case-note");
      if (!noteEl) return;
      const editHidden = noteEl.querySelector(".case-note-edit-hidden");
      const editor = editHidden?.querySelector(".case-note-editor");
      if (!editor) return;
      const currentText = textSpan.dataset.rawNote ?? textSpan.textContent;
      editHidden.hidden = false;
      textSpan.hidden = true;
      editor.dataset.raw = currentText;
      editMarkdownField(editor);
    });

    notesList.addEventListener("focusout", async (event) => {
      const editor = event.target.closest(".case-note-editor");
      if (!editor) return;
      const noteEl = editor.closest(".case-note");
      if (!noteEl) return;
      const caseId = notesList.dataset.caseId || "";
      const noteId = noteEl.dataset.noteId;
      const textSpan = noteEl.querySelector(".case-note-text");
      const editHidden = noteEl.querySelector(".case-note-edit-hidden");

      const note = serializeRichField(editor).trim();
      if (!note) {
        editHidden.hidden = true;
        if (textSpan) textSpan.hidden = false;
        return;
      }
      if (textSpan && textSpan.dataset.rawNote === note) {
        editHidden.hidden = true;
        if (textSpan) textSpan.hidden = false;
        return;
      }
      try {
        const result = await api("PUT", `/api/v1/cases/${caseId}/notes/${noteId}`, { note });
        if (textSpan) {
          textSpan.dataset.rawNote = result.note;
          textSpan.innerHTML = renderNote(result.note);
        }
        editor.dataset.raw = result.note;
        finishMarkdownField(editor);
        editHidden.hidden = true;
        if (textSpan) textSpan.hidden = false;
        toast("Note updated");
      } catch (error) {
        toast(error.message, true);
        // Keep editor open on error
      }
    });

    notesList.addEventListener("click", (event) => {
      const deleteBtn = event.target.closest(".case-note-delete");
      if (!deleteBtn) return;
      event.preventDefault();
      event.stopPropagation();
      const noteEl = deleteBtn.closest(".case-note");
      if (!noteEl) return;
      const caseId = notesList.dataset.caseId || "";
      const noteId = noteEl.dataset.noteId;
      if (!window.confirm("Delete this note?")) return;
      (async () => {
        try {
          await api("DELETE", `/api/v1/cases/${caseId}/notes/${noteId}`);
          noteEl.remove();
          if (notesList.children.length === 0) {
            notesList.textContent = "No notes yet.";
          }
          if (notesList.id === "drawer-case-notes") {
            const countEl = document.getElementById("drawer-case-notes-count");
            if (countEl) {
              countEl.textContent = `Notes (${notesList.querySelectorAll(".case-note").length})`;
            }
          }
          toast("Note deleted");
        } catch (error) {
          toast(error.message, true);
        }
      })();
    });
  }

  wireEditableNoteList(document.getElementById("case-notes-list"));
  wireEditableNoteList(document.getElementById("drawer-case-notes"));

  // Add a note from the case details panel. Delegated because the form is
  // rendered with the case details.
  document.addEventListener("focusout", async (event) => {
    const editor = event.target.closest("#drawer-case-note-form [data-field='note'][data-rich]");
    if (!editor) return;
    const wrapper = document.getElementById("drawer-case-note-form");
    if (!wrapper || wrapper.hidden) return;
    const caseId = wrapper.dataset.caseId;
    const note = serializeRichField(editor).trim();
    if (!note || !caseId) return;
    try {
      const result = await api("POST", `/api/v1/cases/${caseId}/notes`, { note });
      const notesList = document.getElementById("drawer-case-notes");
      if (notesList) {
        notesList.querySelector(".empty-inline")?.remove();
        notesList.insertAdjacentHTML("beforeend", renderPanelNote(result));
        const countEl = document.getElementById("drawer-case-notes-count");
        if (countEl) {
          countEl.textContent = `Notes (${notesList.querySelectorAll(".case-note").length})`;
        }
      }
      editor.dataset.raw = "";
      editor.dataset.editing = "1";
      editor.innerHTML = "";
      wrapper.hidden = true;
      toast("Note added");
    } catch (error) {
      toast(error.message, true);
    }
  });

  // Save case edit (buttons are outside the form, at the bottom of the dialog).
  document.getElementById("case-dialog")?.addEventListener("click", (event) => {
    const saveBtn = event.target.closest("[data-save-case]");
    if (!saveBtn) return;
    event.preventDefault();
    const form = document.getElementById("case-edit-form");
    form?.requestSubmit();
  });

  // Import.
  const aboutForm = document.getElementById("about-form");
  aboutForm?.addEventListener("submit", async (event) => {
    event.preventDefault();
    try {
      const email = aboutForm.elements.user_email.value.trim();
      await api("PUT", "/api/v1/settings", { user_email: email });
      closeDialog(aboutForm.closest("dialog"));
      toast("Saved");
    } catch (error) {
      toast(error.message, true);
    }
  });

  const importForm = document.getElementById("import-form");
  const importJsonLabel = document.getElementById("import-json-label");
  const importPasteHint = document.getElementById("import-paste-hint");

  importForm.addEventListener("submit", async (event) => {
    event.preventDefault();
    const conflict = importForm.elements.conflict.value;
    const sections = Array.from(importForm.elements.sections)
      .filter(cb => cb.checked)
      .map(cb => cb.value)
      .join(",");
    if (!sections) {
      toast("Select at least one section", true);
      return;
    }
    try {
      let response;
      let result = null;
      // Prefer pasted content; fall back to reading the uploaded JSON file.
      const json = importForm.elements.json.value.trim();
      if (json) {
        response = await fetch(`/api/v1/import?conflict=${encodeURIComponent(conflict)}&sections=${encodeURIComponent(sections)}`, {
          method: "POST",
          headers: { "X-CSRF-Token": csrf, "Content-Type": "application/json", "Accept": "application/json" },
          body: json,
        });
      } else {
        const file = importForm.elements.file.files[0];
        if (!file) {
          toast("Choose a JSON file first or paste JSON content", true);
          return;
        }
        const text = await file.text();
        response = await fetch(`/api/v1/import?conflict=${encodeURIComponent(conflict)}&sections=${encodeURIComponent(sections)}`, {
          method: "POST",
          headers: { "X-CSRF-Token": csrf, "Content-Type": "application/json", "Accept": "application/json" },
          body: text,
        });
      }
      const text = await response.text();
      try { result = text ? JSON.parse(text) : null; } catch { result = null; }
      if (!response.ok) throw new Error(result?.error || `Import failed (${response.status})`);
      toast(`Imported ${result.categories} categories, ${result.tags} tags, ${result.accounts} accounts, ${result.cases} cases`);
      closeDialog(document.getElementById("import-dialog"));
      setTimeout(reloadPreservingPanel, 900);
    } catch (error) {
      toast(error.message, true);
    }
  });
  // Export.
  const exportForm = document.getElementById("export-form");
  exportForm.addEventListener("submit", async (event) => {
    event.preventDefault();
    const activeOnly = exportForm.elements.active_only.value;
    const sections = Array.from(exportForm.elements.sections)
      .filter(cb => cb.checked)
      .map(cb => cb.value)
      .join(",");
    if (!sections) {
      toast("Select at least one section", true);
      return;
    }
    closeDialog(document.getElementById("export-dialog"));
    const url = `/api/v1/export?active_only=${encodeURIComponent(activeOnly)}&sections=${encodeURIComponent(sections)}`;
    const a = document.createElement("a");
    a.href = url;
    a.download = `mirador-${new Date().toISOString().slice(0, 10)}.json`;
    a.click();
  });

  // Drag-and-drop for case rows: reorder inside a day, or drop on another day
  // to reschedule. Both are server calls; a date change is a PUT then an
  // optional reorder, exactly like the calendar.
  let dragState = null;

  function clearDragClasses() {
    document.querySelectorAll(".drag-over, .drag-blocked").forEach((element) => {
      element.classList.remove("drag-over", "drag-blocked");
    });
  }

  function canDropOn(element) {
    if (!dragState) return false;
    const container = element.closest("[data-case-list]");
    // A case may change day, but not account: an account-scoped list
    // (data-account-id on the list) only accepts its own rows.
    const accountID = container?.dataset.accountId;
    if (accountID && dragState.accountId && accountID !== dragState.accountId) {
      return false;
    }
    // Dropping a dated case on the "No due date" section would clear its
    // date; that stays a deliberate edit in the case drawer.
    const group = element.closest(".date-group");
    if (group && !group.dataset.date && dragState.dueDate) return false;
    return true;
  }

  // Binds drag-and-drop for case lists. Called once for the server-rendered
  // lists and again whenever the account details panel renders its own cases.
  function setupCaseDrag(root) {
    root.querySelectorAll('.case-row[draggable="true"]').forEach((row) => {
      row.addEventListener("dragstart", (event) => {
        dragState = {
          id: row.dataset.caseId,
          dueDate: row.dataset.dueDate,
          accountId: row.dataset.accountId,
          element: row,
        };
        row.classList.add("dragging");
        event.dataTransfer.effectAllowed = "move";
        event.dataTransfer.setData("text/plain", row.dataset.caseId);
      });
      row.addEventListener("dragend", () => {
        row.classList.remove("dragging");
        clearDragClasses();
        dragState = null;
      });
      row.addEventListener("dragover", (event) => {
        if (!dragState) return;
        event.preventDefault();
        clearDragClasses();
        if (canDropOn(row)) {
          row.classList.add("drag-over");
          event.dataTransfer.dropEffect = "move";
        } else {
          row.classList.add("drag-blocked");
          event.dataTransfer.dropEffect = "none";
        }
      });
      row.addEventListener("dragleave", () => {
        row.classList.remove("drag-over", "drag-blocked");
      });
      row.addEventListener("drop", async (event) => {
        if (!dragState) return;
        event.preventDefault();
        event.stopPropagation();
        const target = row;
        if (!canDropOn(target)) {
          clearDragClasses();
          return;
        }
        await dropIntoList(target.closest("[data-case-list]"), event.clientY, target);
      });
    });

    root.querySelectorAll("[data-case-list]").forEach((list) => {
      list.addEventListener("dragover", (event) => {
        if (!dragState) return;
        event.preventDefault();
        clearDragClasses();
        if (canDropOn(list)) {
          list.classList.add("drag-over");
          event.dataTransfer.dropEffect = "move";
        } else {
          list.classList.add("drag-blocked");
          event.dataTransfer.dropEffect = "none";
        }
      });
      list.addEventListener("dragleave", () => {
        list.classList.remove("drag-over", "drag-blocked");
      });
      list.addEventListener("drop", async (event) => {
        if (!dragState) return;
        event.preventDefault();
        event.stopPropagation();
        if (!canDropOn(list)) {
          clearDragClasses();
          return;
        }
        await dropIntoList(list, event.clientY, null);
      });
    });

    root.querySelectorAll(".date-group").forEach((group) => {
      group.addEventListener("dragover", (event) => {
        if (!dragState) return;
        event.preventDefault();
        clearDragClasses();
        if (canDropOn(group)) {
          group.classList.add("drag-over");
          event.dataTransfer.dropEffect = "move";
        } else {
          group.classList.add("drag-blocked");
          event.dataTransfer.dropEffect = "none";
        }
      });
      group.addEventListener("dragleave", () => {
        group.classList.remove("drag-over", "drag-blocked");
      });
      group.addEventListener("drop", async (event) => {
        if (!dragState) return;
        event.preventDefault();
        if (!canDropOn(group)) {
          clearDragClasses();
          return;
        }
        const list = group.querySelector("[data-case-list]");
        if (list) await dropIntoList(list, event.clientY, null);
      });
    });
  }

  setupCaseDrag(document);

  // Calendar: drag a case chip onto another day to reschedule it, or onto a
  // spot inside a day to re-order it. Delegated, so the handler survives the
  // <main> swap that follows a drop. The case drawer's due-date field stays
  // the non-drag way to move a case (WCAG 2.5.7).
  (function setupCalendarDrag() {
    let calDrag = null;

    const clearCalDrop = () => {
      document.querySelectorAll(".cal-day.cal-drop").forEach((cell) => cell.classList.remove("cal-drop"));
    };

    document.addEventListener("dragstart", (event) => {
      const chip = event.target.closest?.(".cal-case");
      if (!chip) return;
      calDrag = { id: chip.dataset.id, dueDate: chip.dataset.dueDate, element: chip };
      chip.classList.add("cal-dragging");
      event.dataTransfer.effectAllowed = "move";
      event.dataTransfer.setData("text/plain", chip.dataset.id);
    });

    document.addEventListener("dragend", (event) => {
      const chip = event.target.closest?.(".cal-case");
      if (chip) chip.classList.remove("cal-dragging");
      clearCalDrop();
      calDrag = null;
    });

    document.addEventListener("dragover", (event) => {
      if (!calDrag) return;
      const cell = event.target.closest?.(".cal-day");
      if (!cell) return;
      event.preventDefault();
      clearCalDrop();
      cell.classList.add("cal-drop");
      event.dataTransfer.dropEffect = "move";
    });

    document.addEventListener("drop", async (event) => {
      if (!calDrag) return;
      const cell = event.target.closest?.(".cal-day");
      if (!cell) return;
      event.preventDefault();
      const drag = calDrag;
      clearCalDrop();
      await dropOnCalendarDay(cell, drag, event.clientY);
    });

    // Sort order for a slot: midway between its neighbours, or one step past
    // the edge of the day. Null means "leave it where the server put it".
    function orderForSlot(chips, insertAt) {
      const prev = insertAt > 0 ? chips[insertAt - 1] : null;
      const next = insertAt < chips.length ? chips[insertAt] : null;
      const prevOrder = prev ? Number.parseFloat(prev.dataset.sortOrder) : null;
      const nextOrder = next ? Number.parseFloat(next.dataset.sortOrder) : null;
      if (prevOrder !== null && nextOrder !== null) return (prevOrder + nextOrder) / 2;
      if (prevOrder !== null) return prevOrder + 1;
      if (nextOrder !== null) return nextOrder - 1;
      return null;
    }

    async function dropOnCalendarDay(cell, drag, clientY) {
      const date = cell.dataset.date;
      if (!date) return;
      const chips = Array.from(cell.querySelectorAll(".cal-case")).filter((chip) => chip !== drag.element);
      let insertAt = chips.length;
      for (let i = 0; i < chips.length; i += 1) {
        const rect = chips[i].getBoundingClientRect();
        if (clientY < rect.top + rect.height / 2) {
          insertAt = i;
          break;
        }
      }
      const order = orderForSlot(chips, insertAt);
      try {
        if (date !== drag.dueDate) {
          await api("PUT", `/api/v1/cases/${drag.id}`, { due_date: date });
        }
        // Dropping past the last chip of a new day needs no extra call: the
        // date update already appended it at the end of that day.
        if (order !== null) {
          await api("PATCH", `/api/v1/cases/${drag.id}/reorder`, { due_date: date, sort_order: order });
        }
        reloadPreservingPanel();
      } catch (error) {
        toast(error.message, true);
      }
    }
  })();

  async function dropIntoList(list, clientY, targetRow) {
    if (!list || !dragState) return;
    // Snapshot the drag state: dragend fires while the reorder request is in
    // flight and clears the global, which would break the in-place move below.
    const drag = dragState;
    if (targetRow === drag.element) return;
    // Where the case would land: the target row's date, else the list's date
    // (date-grouped Cases page). A nested list without its own date keeps the
    // dragged date, so only real dropzones cause a reschedule.
    const targetDate = targetRow
      ? (targetRow.dataset.dueDate || drag.dueDate)
      : (list.dataset.date ?? drag.dueDate);
    const sameDateRows = Array.from(list.querySelectorAll('.case-row[draggable="true"]')).filter((row) => {
      if (row === drag.element) return false;
      if (row.dataset.dueDate !== targetDate) return false;
      if (list.dataset.accountId && row.dataset.accountId !== drag.accountId) return false;
      return true;
    });

    let insertAt = sameDateRows.length;
    if (targetRow) {
      const targetIndex = sameDateRows.indexOf(targetRow);
      const rect = targetRow.getBoundingClientRect();
      insertAt = targetIndex >= 0
        ? targetIndex + (clientY > rect.top + rect.height / 2 ? 1 : 0)
        : sameDateRows.length;

    } else {
      for (let i = 0; i < sameDateRows.length; i += 1) {
        const rect = sameDateRows[i].getBoundingClientRect();
        if (clientY < rect.top + rect.height / 2) {
          insertAt = i;
          break;
        }
      }
    }

    const previous = insertAt > 0 ? sameDateRows[insertAt - 1] : null;
    const next = insertAt < sameDateRows.length ? sameDateRows[insertAt] : null;
    const previousOrder = previous ? Number.parseFloat(previous.dataset.sortOrder) : null;
    const nextOrder = next ? Number.parseFloat(next.dataset.sortOrder) : null;

    let order;
    if (previousOrder !== null && nextOrder !== null) {
      order = (previousOrder + nextOrder) / 2;
    } else if (previousOrder !== null) {
      order = previousOrder + 1;
    } else if (nextOrder !== null) {
      order = nextOrder - 1;
    } else {
      order = 0;
    }

    const dateChanged = targetDate !== drag.dueDate;
    try {
      // A date change appends the case to the end of the new day, so the
      // reorder below is only needed to place it among existing rows.
      if (dateChanged) {
        await api("PUT", `/api/v1/cases/${drag.id}`, { due_date: targetDate });
      }
      if (!(dateChanged && sameDateRows.length === 0)) {
        await api("PATCH", `/api/v1/cases/${drag.id}/reorder`, {
          due_date: targetDate,
          sort_order: order,
        });
      }
      clearDragClasses();
      if (dateChanged) {
        // The case left one date group and joined another: repaint so both
        // headers, counts and rows come from the server.
        reloadPreservingPanel();
        return;
      }
      // Reorder in place: no reload, so the panel, selection and scroll stay
      // exactly where they are. The new sort_order keeps later drags in this
      // page consistent with the order the server just stored.
      const row = drag.element;
      if (next && next.parentNode) {
        next.parentNode.insertBefore(row, next);
      } else if (previous && previous.parentNode) {
        previous.parentNode.insertBefore(row, previous.nextSibling);
      } else {
        list.appendChild(row);
      }
      row.dataset.sortOrder = String(order);
    } catch (error) {
      toast(error.message, true);
    }
  }

  // Drag-and-drop: reorder categories.
  let dragCategoryState = null;

  function setupCategoryDrag(root) {
    root.querySelectorAll('[data-draggable-category]').forEach((category) => {
      category.addEventListener("dragstart", (event) => {
        // Prevent the dragstart from bubbling into nested/ancestor draggable
        // elements (e.g. accounts inside a category) so that dragging a category
        // only sets dragCategoryState and never corrupts dragAccountState.
        event.stopPropagation();
        dragCategoryState = {
          id: category.dataset.categoryId,
          sortOrder: Number.parseFloat(category.dataset.categorySortOrder) || 0,
          element: category,
        };
        category.classList.add("dragging");
        event.dataTransfer.effectAllowed = "move";
        event.dataTransfer.setData("text/plain", category.dataset.categoryId);
      });
      category.addEventListener("dragend", () => {
        category.classList.remove("dragging");
        clearDragClasses();
        dragCategoryState = null;
      });
      category.addEventListener("dragover", (event) => {
        if (!dragCategoryState && !dragAccountState) return;
        event.preventDefault();
        // When an account is being dragged over an account row inside this
        // category, let that row keep the hover highlight; only mark the
        // category itself when hovering its header or empty space.
        if (dragAccountState && event.target.closest('[data-draggable-account]')) {
          return;
        }
        clearDragClasses();
        category.classList.add("drag-over");
        event.dataTransfer.dropEffect = "move";
      });
      category.addEventListener("dragleave", () => {
        category.classList.remove("drag-over");
      });
      category.addEventListener("drop", async (event) => {
        if (!dragCategoryState && !dragAccountState) return;
        event.preventDefault();
        event.stopPropagation();
        const target = category;
        if (dragAccountState) {
          // Account dropped onto this category (e.g. an empty category has no
          // account row to receive the drop, so the event bubbles here).
          await dropAccountIntoCategory(target);
          return;
        }
        if (target === dragCategoryState.element) {
          clearDragClasses();
          return;
        }
        await dropCategoryIntoPosition(target, event.clientY, dragCategoryState.element);
      });
    });
  }

  setupCategoryDrag(document);

  async function dropCategoryIntoPosition(target, clientY, draggedElement) {
    if (!dragCategoryState) return;
    const categories = Array.from(document.querySelectorAll('[data-draggable-category]')).filter((c) => c !== draggedElement);
    let insertAt = categories.length;
    const rect = target.getBoundingClientRect();
    const targetIndex = categories.indexOf(target);
    if (targetIndex >= 0) {
      insertAt = targetIndex + (clientY > rect.top + rect.height / 2 ? 1 : 0);
    } else {
      for (let i = 0; i < categories.length; i += 1) {
        const r = categories[i].getBoundingClientRect();
        if (clientY < r.top + r.height / 2) {
          insertAt = i;
          break;
        }
      }
    }

    const previous = insertAt > 0 ? categories[insertAt - 1] : null;
    const next = insertAt < categories.length ? categories[insertAt] : null;
    const previousOrder = previous ? Number.parseFloat(previous.dataset.categorySortOrder) || 0 : null;
    const nextOrder = next ? Number.parseFloat(next.dataset.categorySortOrder) || 0 : null;

    let order;
    if (previousOrder !== null && nextOrder !== null) {
      order = (previousOrder + nextOrder) / 2;
    } else if (previousOrder !== null) {
      order = previousOrder + 1;
    } else if (nextOrder !== null) {
      order = nextOrder - 1;
    } else {
      order = 0;
    }

    try {
      await api("PATCH", `/api/v1/categories/${dragCategoryState.id}/reorder`, {
        sort_order: order,
      });
      clearDragClasses();
      reloadPreservingScroll();
    } catch (error) {
      toast(error.message, true);
    }
  }

  // Drag-and-drop: move accounts between categories.
  let dragAccountState = null;

  document.querySelectorAll('[data-draggable-account]').forEach((account) => {
    account.addEventListener("dragstart", (event) => {
      // Prevent the dragstart from bubbling up to the ancestor category
      // (which is also draggable) so that dragging an account only sets
      // dragAccountState and never populates dragCategoryState. Without this,
      // dragging an account would mark the whole category as the drag source
      // and dropping could reorder the category instead of moving the account.
      event.stopPropagation();
      dragAccountState = {
        id: account.dataset.accountId,
        element: account,
      };
      account.classList.add("dragging");
      event.dataTransfer.effectAllowed = "move";
      event.dataTransfer.setData("text/plain", account.dataset.accountId);
    });
    account.addEventListener("dragend", () => {
      account.classList.remove("dragging");
      clearDragClasses();
      dragAccountState = null;
    });
    account.addEventListener("dragover", (event) => {
      if (!dragAccountState) return;
      event.preventDefault();
      clearDragClasses();
      account.classList.add("drag-over");
      event.dataTransfer.dropEffect = "move";
    });
    account.addEventListener("dragleave", () => {
      account.classList.remove("drag-over");
    });
    account.addEventListener("drop", async (event) => {
      if (!dragAccountState) return;
      event.preventDefault();
      event.stopPropagation();
      const target = account;
      if (target === dragAccountState.element) {
        clearDragClasses();
        return;
      }
      await dropAccountIntoCategory(target);
    });
  });

  async function dropAccountIntoCategory(target) {
    if (!dragAccountState) return;
    // dragend clears the global while the move request is in flight.
    const drag = dragAccountState;
    const targetCategoryElement = target.closest('[data-category-id]');
    if (!targetCategoryElement) {
      toast("Cannot move account outside a category.", true);
      clearDragClasses();
      return;
    }
    const targetCategoryId = targetCategoryElement.dataset.categoryId;

    try {
      await api("PATCH", `/api/v1/accounts/${drag.id}/move`, {
        category_id: Number(targetCategoryId),
        sort_order: 0,
      });
      clearDragClasses();
      // Reload for the new row position: the server sorts with SQLite's NOCASE
      // (ASCII only) and the browser's locale collation cannot match it exactly.
      // reloadPreservingScroll also restores scroll position and open panel.
      reloadPreservingScroll();
    } catch (error) {
      toast(error.message, true);
    }
  }

  // Restore the details panel after a save that required a full reload (for
  // example, editing an account can move its row to another category).
  let restoredPanelView = null;
  try {
    restoredPanelView = JSON.parse(sessionStorage.getItem("mirador.panelView") || "null");
    sessionStorage.removeItem("mirador.panelView");
  } catch (error) {
    restoredPanelView = null;
  }
  if (restoredPanelView) {
    restorePanelView(restoredPanelView);
  }

  // Split pane divider: accounts list <-> account details panel.
  // Opens at 50% (or the last dragged position, persisted in localStorage)
  // and can be dragged to adjust the split. Re-initializable after filter
  // swaps replace <main> innerHTML (which detaches the old split elements).
  let splitRightPct = 50;
  let splitEls = null;

  function getSplitEls() {
    const split = document.querySelector(".container.split");
    const divider = document.querySelector(".split-divider");
    const left = document.querySelector(".split-left");
    const right = document.getElementById("account-details-panel");
    return split && divider && left && right ? { split, divider, left, right } : null;
  }

  function setupSplitter() {
    const els = getSplitEls();
    if (!els) return;
    splitEls = els;
    const { split, divider, left, right } = els;

    try {
      const saved = localStorage.getItem("mirador.splitRightPct");
      if (saved) splitRightPct = Number(saved);
    } catch { }
    if (!Number.isFinite(splitRightPct) || splitRightPct < 20 || splitRightPct > 80) splitRightPct = 50;

    function place(value) {
      value = Math.min(Math.max(value, 20), 80);
      splitRightPct = value;
      right.style.flexBasis = value + "%";
      left.style.flexBasis = (100 - value) + "%";
      divider.style.left = (100 - value) + "%";
      divider.setAttribute("aria-valuenow", String(value));
      try { localStorage.setItem("mirador.splitRightPct", String(value)); } catch { }
    }

    let dragging = false;
    let startX = 0;
    let startPct = 50;

    function onMouseMove(event) {
      if (!dragging) return;
      const rect = split.getBoundingClientRect();
      if (!rect.width) return;
      place(startPct - ((event.clientX - startX) / rect.width) * 100);
    }

    function onMouseUp() {
      if (!dragging) return;
      dragging = false;
      divider.classList.remove("dragging");
      document.body.style.cursor = "";
      document.body.style.userSelect = "";
      document.removeEventListener("mousemove", onMouseMove);
    }

    divider.addEventListener("mousedown", (event) => {
      event.preventDefault();
      dragging = true;
      startX = event.clientX;
      startPct = splitRightPct;
      divider.classList.add("dragging");
      document.body.style.cursor = "col-resize";
      document.body.style.userSelect = "none";
      document.addEventListener("mousemove", onMouseMove);
      document.addEventListener("mouseup", onMouseUp, { once: true });
    });

    // Keyboard: move the divider with arrow keys.
    divider.addEventListener("keydown", (event) => {
      if (event.key === "ArrowLeft") {
        event.preventDefault();
        place(splitRightPct - 1);
      } else if (event.key === "ArrowRight") {
        event.preventDefault();
        place(splitRightPct + 1);
      } else if (event.key === "Home") {
        event.preventDefault();
        place(20);
      } else if (event.key === "End") {
        event.preventDefault();
        place(80);
      }
    });

    // (Re)apply the saved width whenever the details panel is opened.
    window.applySplit = () => place(splitRightPct);
    // A panel restored from sessionStorage is already visible at setup time.
    if (!right.hasAttribute("hidden")) place(splitRightPct);
  }

  setupSplitter();

  // Re-initialize the splitter after filter swaps replace <main> innerHTML,
  // which detaches the old split elements and inserts new ones from the server.
  window.reinitSplitter = setupSplitter;

  // Celebration toggle next to the theme controls. Purely client-side, so
  // localStorage is enough; off is opt-in and survives reloads.
  (function setupCelebration() {
    const btn = document.querySelector("[data-toggle-confetti]");
    if (!btn) return;
    const apply = (enabled) => {
      btn.setAttribute("aria-pressed", String(enabled));
      btn.setAttribute(
        "aria-label",
        enabled ? "Disable celebration animation" : "Enable celebration animation"
      );
      try {
        localStorage.setItem("mirador.confetti", String(enabled));
      } catch {
        // Storage can fail in private modes; the toggle still works for this load.
      }
    };
    apply(!celebrationDisabled());
    btn.addEventListener("click", () => {
      apply(btn.getAttribute("aria-pressed") !== "true");
    });
  })();

  // Compact view for the account list. Stored in localStorage and a cookie so
  // the server can render it on the initial page load.
  (function setupCompact() {
    const btn = document.querySelector("[data-toggle-compact]");
    if (!btn) return;
    const apply = (compact) => {
      if (compact) document.body.classList.add("compact");
      else document.body.classList.remove("compact");
      btn.setAttribute("aria-pressed", String(compact));
      try { localStorage.setItem("mirador.compact", String(compact)); } catch { }
      try {
        document.cookie = "mirador_compact=" + String(compact) + "; path=/; max-age=31536000";
      } catch { }
    };
    try {
      const saved = localStorage.getItem("mirador.compact");
      if (saved !== null) apply(saved === "true");
    } catch { }
    btn.addEventListener("click", () => {
      const compact = btn.getAttribute("aria-pressed") !== "true";
      apply(compact);
    });
  })();

  // Theme menu: select Corporate or Terminal theme
  (function setupThemeMenu() {
    const details = document.querySelector("[data-theme-menu]");
    if (!details) return;
    const summary = details.querySelector("summary");
    const panel = details.querySelector(".facet-panel");
    if (!summary || !panel) return;

    // Sync theme class from localStorage if present
    try {
      const saved = localStorage.getItem("mirador.terminal");
      if (saved !== null) {
        const terminal = saved === "true";
        if (terminal) document.body.classList.add("terminal-theme");
        else document.body.classList.remove("terminal-theme");
      }
    } catch { }

    // Position the dropdown panel to the right of the sidebar button,
    // using position:fixed so it escapes the sidebar's overflow clipping.
    function positionPanel() {
      const rect = summary.getBoundingClientRect();
      panel.style.position = "fixed";
      panel.style.left = rect.right + "px";
      panel.style.top = rect.top + "px";
      panel.style.width = "auto";
      panel.style.minWidth = "10rem";
      panel.style.zIndex = "300";
    }

    details.addEventListener("toggle", () => {
      if (details.open) {
        positionPanel();
      } else {
        panel.style.position = "";
        panel.style.left = "";
        panel.style.top = "";
        panel.style.width = "";
        panel.style.minWidth = "";
        panel.style.zIndex = "";
      }
    });

    details.querySelectorAll("[data-set-theme]").forEach(btn => {
      btn.addEventListener("click", (e) => {
        e.preventDefault();
        const theme = btn.getAttribute("data-set-theme");
        const isTerminal = theme === "terminal";
        if (isTerminal) document.body.classList.add("terminal-theme");
        else document.body.classList.remove("terminal-theme");
        try { localStorage.setItem("mirador.terminal", String(isTerminal)); } catch { }
        try {
          document.cookie = "mirador_terminal=" + String(isTerminal) + "; path=/; max-age=31536000";
        } catch { }
        window.location.reload();
      });
    });
  })();

  // Update check: compares the running build against the latest GitHub release.
  // Clicking only opens the releases page when an update is actually available.
  (function setupUpdateCheck() {
    const UPDATE_CHECK_REPO = "jplassnibatt/mirador";
    const btn = document.querySelector("[data-check-update]");
    if (!btn) return;
    // Strip a leading "v" so "1.0.0" compares equal to tag "v1.0.0".
    const APP_VERSION = (btn.getAttribute("data-app-version") || "dev").replace(/^v/, "");

    // Simple semver "is a greater than b" for tags like 1.0.0, 1.0.1, 1.1.0.
    function versionGt(a, b) {
      const pa = a.split(".").map(Number);
      const pb = b.split(".").map(Number);
      for (let i = 0; i < Math.max(pa.length, pb.length); i++) {
        const x = pa[i] || 0;
        const y = pb[i] || 0;
        if (x > y) return true;
        if (x < y) return false;
      }
      return false;
    }

    async function checkForUpdates() {
      if (APP_VERSION === "dev") return;
      try {
        const res = await fetch(
          `https://api.github.com/repos/${UPDATE_CHECK_REPO}/releases/latest`,
          { headers: { Accept: "application/vnd.github+json" } },
        );
        if (!res.ok) return;
        const data = await res.json();
        const latest = (data.tag_name || data.name || "").replace(/^v/, "");
        if (!latest) return;

        if (versionGt(latest, APP_VERSION)) {
          btn.classList.add("update-available");
          btn.textContent = `Update available (v${latest})`;
          btn.title = `Update available: v${latest}`;
        } else if (versionGt(APP_VERSION, latest)) {
          btn.classList.remove("update-available");
          btn.textContent = `Ahead of latest version (v${latest})`;
          btn.title = `You are running v${APP_VERSION}, latest is v${latest}`;
        } else {
          btn.classList.remove("update-available");
          btn.textContent = "Up to date";
          btn.title = `Up to date (v${latest})`;
        }
      } catch {
        // Silently fail — network may be unavailable or rate-limited.
      }
    }

    btn.addEventListener("click", (e) => {
      e.preventDefault();
      if (APP_VERSION === "dev") {
        window.open(`https://github.com/${UPDATE_CHECK_REPO}/releases/latest`, "_blank");
        return;
      }
      if (btn.classList.contains("update-available")) {
        window.open(`https://github.com/${UPDATE_CHECK_REPO}/releases/latest`, "_blank");
      }
    });
    checkForUpdates();
  })();
})();
