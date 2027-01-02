// Makes the curators' entry pickers searchable. Each is a <select>, which a
// browser without scripts shows, and which stays the form's field: the script
// hides it behind a text field with a list of the entries that match, after
// https://www.w3.org/WAI/ARIA/apg/patterns/combobox/.

interface Entry {
  value: string;
  label: string;
  /** What is searched: the label, and then the entry's other names. */
  title: string;
  names: string[];
}

// Without case and accents, so that "ryuo" finds "Ryūō".
const plain = (text: string) => text.normalize("NFKD").replace(/\p{M}/gu, "").toLowerCase();

let pickers = 0;

function enhance(select: HTMLSelectElement): void {
  const label = select.closest("label")!;
  const id = `entry-picker-${++pickers}`;
  const [empty, ...options] = select.options;
  const entries: Entry[] = options.map((option) => ({
    value: option.value,
    label: option.text,
    title: plain(option.text),
    names: (option.dataset.names ?? "").split("\n").filter(Boolean),
  }));

  const input = document.createElement("input");
  input.type = "text";
  input.autocomplete = "off";
  input.placeholder = empty!.text;
  input.required = select.required;
  // A hidden field that is required would stop the form without a word.
  select.required = false;
  select.hidden = true;
  const list = document.createElement("ul");
  list.id = `${id}-list`;
  list.setAttribute("role", "listbox");
  list.setAttribute("aria-label", "Entries");
  const status = document.createElement("p");
  status.setAttribute("role", "status");
  const popup = document.createElement("div");
  popup.className = "entry-picker-popup";
  popup.hidden = true;
  popup.append(list, status);
  for (const [name, value] of Object.entries({
    role: "combobox", "aria-autocomplete": "list", "aria-expanded": "false", "aria-controls": list.id,
  })) input.setAttribute(name, value);

  const picker = document.createElement("div");
  picker.className = "entry-picker";
  label.replaceWith(picker);
  // Before the select, as a label names the first field in it.
  select.before(input);
  picker.append(label, popup);

  let active: HTMLElement | undefined;
  const chosenLabel = () => (select.value ? select.selectedOptions[0]!.text : "");
  const activate = (option?: HTMLElement) => {
    active?.setAttribute("aria-selected", "false");
    active = option;
    if (!option) {
      input.removeAttribute("aria-activedescendant");
      return;
    }
    option.setAttribute("aria-selected", "true");
    input.setAttribute("aria-activedescendant", option.id);
    option.scrollIntoView({ block: "nearest" });
  };
  const close = () => {
    popup.hidden = true;
    input.setAttribute("aria-expanded", "false");
    activate();
  };
  const choose = (value: string) => {
    select.value = value;
    input.value = chosenLabel();
    close();
  };
  // Lists the entries that have every word of the query, in their title and
  // year or in one of their other names.
  const open = (query: string) => {
    const words = plain(query).split(/\s+/).filter(Boolean);
    const matches = (text: string) => words.every((word) => text.includes(word));
    const shown: HTMLElement[] = [];
    for (const entry of entries) {
      const inTitle = matches(entry.title);
      const name = inTitle ? undefined : entry.names.find((name) => matches(plain(name)));
      if (!inTitle && name === undefined) continue;
      const option = document.createElement("li");
      option.id = `${id}-${entry.value}`;
      option.setAttribute("role", "option");
      option.setAttribute("aria-selected", "false");
      option.dataset.value = entry.value;
      option.textContent = entry.label;
      if (name !== undefined) {
        const other = document.createElement("span");
        other.className = "muted";
        other.textContent = name;
        option.append(" ", other);
      }
      shown.push(option);
    }
    activate();
    list.replaceChildren(...shown);
    status.textContent = shown.length === 0 ? "No entry matches." : shown.length === 1 ? "1 entry" : `${shown.length} entries`;
    popup.hidden = false;
    input.setAttribute("aria-expanded", "true");
    // The best guess: the entry chosen, or the first that matches.
    activate(words.length ? shown[0] : shown.find((option) => option.dataset.value === select.value));
  };

  input.value = chosenLabel();
  input.addEventListener("focus", () => input.select());
  input.addEventListener("click", () => {
    if (popup.hidden) open("");
  });
  input.addEventListener("input", () => open(input.value));
  input.addEventListener("keydown", (event) => {
    // Keys belong to the input method while it composes a word.
    if (event.isComposing) return;
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      if (popup.hidden) {
        open("");
        return;
      }
      const down = event.key === "ArrowDown";
      const next = down ? active?.nextElementSibling : active?.previousElementSibling;
      activate((next ?? (down ? list.firstElementChild : list.lastElementChild) ?? undefined) as HTMLElement | undefined);
    } else if (event.key === "Enter" && !popup.hidden) {
      // Chooses, and does not send the form yet.
      event.preventDefault();
      if (active) choose(active.dataset.value!);
    } else if (event.key === "Escape" && !popup.hidden) {
      event.preventDefault();
      choose(select.value);
    }
  });
  // What was typed but not chosen is dropped; an emptied field chooses none.
  input.addEventListener("blur", () => choose(input.value.trim() ? select.value : ""));
  // The field keeps the focus while the list is scrolled and clicked.
  popup.addEventListener("mousedown", (event) => event.preventDefault());
  list.addEventListener("click", (event) => {
    const option = (event.target as Element).closest<HTMLElement>("[role=option]");
    if (option) choose(option.dataset.value!);
  });
}

for (const select of document.querySelectorAll<HTMLSelectElement>("select.entry-select")) enhance(select);
