const colorPalette = [
    '#FF6B6B', // Coral Red
    '#4ECDC4', // Turquoise
    '#45B7D1', // Sky Blue
    '#FFA07A', // Light Salmon
    '#98D8C8', // Mint
    '#F7DC6F', // Yellow
    '#BB8FCE', // Lavender
    '#85C1E2', // Light Blue
    '#F8B739', // Orange
    '#52B788', // Green
    '#E76F51', // Terra Cotta
    '#A8DADC'  // Powder Blue
];
const currencyBehaviors = {
    usd: {symbol: "$", useComma: false, useDecimals: true, useSpace: false, right: false},
    eur: {symbol: "€", useComma: true, useDecimals: true, useSpace: false, right: false},
    gbp: {symbol: "£", useComma: false, useDecimals: true, useSpace: false, right: false},
    jpy: {symbol: "¥", useComma: false, useDecimals: false, useSpace: false, right: false},
    cny: {symbol: "¥", useComma: false, useDecimals: true, useSpace: false, right: false},
    krw: {symbol: "₩", useComma: false, useDecimals: false, useSpace: false, right: false},
    inr: {symbol: "₹", useComma: false, useDecimals: true, useSpace: false, right: false},
    rub: {symbol: "₽", useComma: true, useDecimals: true, useSpace: false, right: false},
    brl: {symbol: "R$", useComma: true, useDecimals: true, useSpace: false, right: false},
    zar: {symbol: "R", useComma: false, useDecimals: true, useSpace: true, right: true},
    aed: {symbol: "AED", useComma: false, useDecimals: true, useSpace: true, right: true},
    aud: {symbol: "A$", useComma: false, useDecimals: true, useSpace: false, right: false},
    cad: {symbol: "C$", useComma: false, useDecimals: true, useSpace: false, right: false},
    chf: {symbol: "Fr", useComma: false, useDecimals: true, useSpace: true, right: true},
    hkd: {symbol: "HK$", useComma: false, useDecimals: true, useSpace: false, right: false},
    bdt: {symbol: "৳", useComma: false, useDecimals: true, useSpace: false, right: false},
    sgd: {symbol: "S$", useComma: false, useDecimals: true, useSpace: false, right: false},
    thb: {symbol: "฿", useComma: false, useDecimals: true, useSpace: false, right: false},
    try: {symbol: "₺", useComma: true, useDecimals: true, useSpace: false, right: false},
    mxn: {symbol: "Mex$", useComma: false, useDecimals: true, useSpace: false, right: false},
    php: {symbol: "₱", useComma: false, useDecimals: true, useSpace: false, right: false},
    pln: {symbol: "zł", useComma: true, useDecimals: true, useSpace: true, right: true},
    sek: {symbol: "kr", useComma: false, useDecimals: true, useSpace: true, right: true},
    nzd: {symbol: "NZ$", useComma: false, useDecimals: true, useSpace: false, right: false},
    dkk: {symbol: "kr.", useComma: true, useDecimals: true, useSpace: true, right: true},
    idr: {symbol: "Rp", useComma: false, useDecimals: true, useSpace: true, right: true},
    ils: {symbol: "₪", useComma: false, useDecimals: true, useSpace: false, right: false},
    vnd: {symbol: "₫", useComma: true, useDecimals: false, useSpace: true, right: true},
    myr: {symbol: "RM", useComma: false, useDecimals: true, useSpace: false, right: false},
    mad: {symbol: "DH", useComma: false, useDecimals: true, useSpace: true, right: true},
};

function formatCurrency(amount) {
    return formatCurrencyIn(amount, currentCurrency);
}

// Formats an amount in any supported currency (formatCurrency uses the base currency)
function formatCurrencyIn(amount, currencyCode) {
    const behavior = currencyBehaviors[currencyCode] || {
        symbol: "$",
        useComma: false,
        useDecimals: true,
        useSpace: false,
        right: false,
    };
    const isNegative = amount < 0;
    const absAmount = Math.abs(amount);
    const options = {
        minimumFractionDigits: behavior.useDecimals ? 2 : 0,
        maximumFractionDigits: behavior.useDecimals ? 2 : 0,
    };
    let formattedAmount = new Intl.NumberFormat(behavior.useComma ? "de-DE" : "en-US",options).format(absAmount);
    let result = behavior.right
        ? `${formattedAmount}${behavior.useSpace ? " " : ""}${behavior.symbol}`
        : `${behavior.symbol}${behavior.useSpace ? " " : ""}${formattedAmount}`;
    return isNegative ? `-${result}` : result;
}

function getUserTimeZone() {
    return Intl.DateTimeFormat().resolvedOptions().timeZone;
}

function formatMonth(date) {
    return date.toLocaleDateString('en-US', {
        year: 'numeric',
        month: 'long',
        timeZone: getUserTimeZone()
    });
}

function getISODateWithLocalTime(dateInput) {
    const [year, month, day] = dateInput.split('-').map(Number);
    const now = new Date();
    const hours = now.getHours();
    const minutes = now.getMinutes();
    const seconds = now.getSeconds();
    const localDateTime = new Date(year, month - 1, day, hours, minutes, seconds);
    return localDateTime.toISOString();
}

// Short local date without time, e.g. "Nov 28, 2026"
function formatShortDate(utcDateString) {
    return new Date(utcDateString).toLocaleDateString('en-US', {
        month: 'short',
        day: 'numeric',
        year: 'numeric',
        timeZone: getUserTimeZone()
    });
}

function formatDateFromUTC(utcDateString) {
    const date = new Date(utcDateString);
    return date.toLocaleDateString('en-US', {
        month: 'short',
        day: 'numeric',
        year: 'numeric',
        hour: '2-digit',
        minute: '2-digit',
        timeZoneName: 'short'
    });
}

function updateMonthDisplay() {
    const currentMonthEl = document.getElementById('currentMonth');
    if (currentMonthEl) {
        currentMonthEl.textContent = formatMonth(currentDate);
    }
}

function getMonthBounds(date) {
    const localDate = new Date(date);
    if (startDate === 1) {
        const startLocal = new Date(localDate.getFullYear(), localDate.getMonth(), 1);
        const endLocal = new Date(localDate.getFullYear(), localDate.getMonth() + 1, 0, 23, 59, 59, 999);
        return { start: new Date(startLocal.toISOString()), end: new Date(endLocal.toISOString()) };
    }
    let thisMonthStartDate = startDate;
    let prevMonthStartDate = startDate;

    const currentMonth = localDate.getMonth();
    const currentYear = localDate.getFullYear();
    const daysInCurrentMonth = new Date(currentYear, currentMonth + 1, 0).getDate();
    thisMonthStartDate = Math.min(thisMonthStartDate, daysInCurrentMonth);
    const prevMonth = currentMonth === 0 ? 11 : currentMonth - 1;
    const prevYear = currentMonth === 0 ? currentYear - 1 : currentYear;
    const daysInPrevMonth = new Date(prevYear, prevMonth + 1, 0).getDate();
    prevMonthStartDate = Math.min(prevMonthStartDate, daysInPrevMonth);

    if (localDate.getDate() < thisMonthStartDate) {
        const startLocal = new Date(prevYear, prevMonth, prevMonthStartDate);
        const endLocal = new Date(currentYear, currentMonth, thisMonthStartDate - 1, 23, 59, 59, 999);
        return { start: new Date(startLocal.toISOString()), end: new Date(endLocal.toISOString()) };
    } else {
        const nextMonth = currentMonth === 11 ? 0 : currentMonth + 1;
        const nextYear = currentMonth === 11 ? currentYear + 1 : currentYear;
        const daysInNextMonth = new Date(nextYear, nextMonth + 1, 0).getDate();
        let nextMonthStartDate = Math.min(startDate, daysInNextMonth);
        const startLocal = new Date(currentYear, currentMonth, thisMonthStartDate);
        const endLocal = new Date(nextYear, nextMonth, nextMonthStartDate - 1, 23, 59, 59, 999);
        return { start: new Date(startLocal.toISOString()), end: new Date(endLocal.toISOString()) };
    }
}

function getMonthExpenses(expenses) {
    const { start, end } = getMonthBounds(currentDate);
    return expenses.filter(exp => {
        const expDate = new Date(exp.date);
        return expDate >= start && expDate <= end;
    }).sort((a, b) => new Date(b.date) - new Date(a.date));
}

function escapeHTML(str) {
    if (typeof str !== 'string') return str;
    return str.replace(/[&<>'"]/g,
        tag => ({
            '&': '&amp;',
            '<': '&lt;',
            '>': '&gt;',
            "'": '&#39;',
            '"': '&quot;'
        }[tag] || tag)
    );
}

// Adds a currency selector to an expense form so amounts can be entered in a
// foreign currency. The server converts them into the base currency using the
// exchange rate for the expense date; this only previews the conversion.
function setupForeignCurrencyInput({ amountId, currencyId, dateId, previewId }) {
    const amountEl = document.getElementById(amountId);
    const currencyEl = document.getElementById(currencyId);
    const dateEl = document.getElementById(dateId);
    const previewEl = document.getElementById(previewId);
    let loaded = false;
    let timer = null;

    const base = () => (currentCurrency || 'usd').toLowerCase();
    const selected = () => currencyEl.value || base();
    const isForeign = () => selected() !== base();
    const has = (code) => [...currencyEl.options].some(o => o.value === code);

    function updatePreview() {
        clearTimeout(timer);
        previewEl.textContent = '';
        previewEl.className = 'fx-preview';
        if (!isForeign()) return;
        const currency = selected();
        const date = dateEl.value;
        previewEl.textContent = 'Fetching exchange rate...';
        timer = setTimeout(async () => {
            try {
                const response = await fetch(`/fx/rate?${new URLSearchParams({ from: currency, date })}`);
                if (!response.ok) throw new Error('rate unavailable');
                const data = await response.json();
                if (currency !== selected() || date !== dateEl.value) return; // inputs changed meanwhile
                const amount = parseFloat(amountEl.value);
                const converted = isNaN(amount)
                    ? ''
                    : `≈ ${formatCurrency(Math.round(amount * data.rate * 100) / 100)} · `;
                previewEl.textContent = `${converted}1 ${currency.toUpperCase()} = ${data.rate} ${data.to.toUpperCase()} (rate of ${data.rateDate})`;
            } catch (e) {
                previewEl.textContent = 'Exchange rate unavailable right now';
                previewEl.classList.add('error');
            }
        }, 250);
    }

    amountEl.addEventListener('input', updatePreview);
    currencyEl.addEventListener('change', updatePreview);
    dateEl.addEventListener('change', updatePreview);

    return {
        // call after currentCurrency is known; only fetches the list once
        async load() {
            if (loaded) return;
            let currencies = [];
            try {
                const response = await fetch('/fx/currencies');
                if (response.ok) currencies = await response.json();
            } catch (e) { /* conversion unavailable: base currency only */ }
            currencyEl.innerHTML = [base(), ...currencies]
                .map(c => `<option value="${escapeHTML(c)}">${escapeHTML(c.toUpperCase())}</option>`)
                .join('');
            currencyEl.value = base();
            currencyEl.style.display = currencies.length ? '' : 'none';
            loaded = true;
        },
        has,
        // adds the foreign-currency fields to an expense payload (payload.amount is signed)
        apply(payload) {
            if (isForeign()) {
                payload.originalAmount = payload.amount;
                payload.originalCurrency = selected();
                payload.rateDate = dateEl.value;
            }
            return payload;
        },
        // select a currency; one that isn't offered in the list (e.g. when editing an
        // expense entered in a currency that's since been hidden) is added temporarily
        set(currency) {
            if (currency && !has(currency)) {
                const option = document.createElement('option');
                option.value = currency;
                option.textContent = currency.toUpperCase();
                option.dataset.temporary = 'true';
                currencyEl.appendChild(option);
                currencyEl.style.display = '';
            }
            currencyEl.value = currency || base();
            updatePreview();
        },
        reset() {
            currencyEl.querySelectorAll('option[data-temporary]').forEach(o => o.remove());
            currencyEl.value = base();
            updatePreview();
        },
    };
}

// Suggests recently used expense names while typing in the name field. Picking a
// suggestion also selects the category/subcategory of the latest expense with that name.
function setupNameSuggestions({ inputId, dropdownId, categoryId, subCategoryId, getExpenses, limit = 8 }) {
    const input = document.getElementById(inputId);
    const dropdown = document.getElementById(dropdownId);
    const categorySelect = document.getElementById(categoryId);
    const subCategorySelect = document.getElementById(subCategoryId);
    let items = [];
    let active = -1;

    // distinct names, most recent first, with the latest expense for each
    function recentNames() {
        const latest = new Map();
        [...(getExpenses() || [])]
            .sort((a, b) => new Date(b.date) - new Date(a.date))
            .forEach(e => {
                const name = (e.name || '').trim();
                const key = name.toLowerCase();
                if (!name || name === '-' || latest.has(key)) return;
                latest.set(key, e);
            });
        return [...latest.values()];
    }

    function matches(query) {
        const q = query.trim().toLowerCase();
        const all = recentNames();
        if (!q || q === '-') return all.slice(0, limit);
        const prefix = all.filter(e => e.name.trim().toLowerCase().startsWith(q));
        const contains = all.filter(e => !e.name.trim().toLowerCase().startsWith(q) && e.name.toLowerCase().includes(q));
        return [...prefix, ...contains]
            .filter(e => e.name.trim().toLowerCase() !== q) // already typed exactly
            .slice(0, limit);
    }

    function hide() {
        dropdown.style.display = 'none';
        active = -1;
    }

    function render(list) {
        items = list;
        active = -1;
        dropdown.innerHTML = '';
        list.forEach((expense, i) => {
            const item = document.createElement('div');
            item.className = 'name-suggestion';
            const name = document.createElement('span');
            name.textContent = expense.name;
            const meta = document.createElement('span');
            meta.className = 'name-suggestion-meta';
            meta.textContent = expense.subCategory ? `${expense.category} › ${expense.subCategory}` : expense.category;
            item.append(name, meta);
            // mousedown fires before the input loses focus
            item.addEventListener('mousedown', e => { e.preventDefault(); pick(i); });
            dropdown.appendChild(item);
        });
        dropdown.style.display = list.length ? 'block' : 'none';
    }

    function highlight(index) {
        const children = [...dropdown.children];
        if (!children.length) return;
        active = (index + children.length) % children.length;
        children.forEach((c, i) => c.classList.toggle('active', i === active));
        children[active].scrollIntoView({ block: 'nearest' });
    }

    async function pick(index) {
        const expense = items[index];
        if (!expense) return;
        input.value = expense.name;
        hide();
        if (![...categorySelect.options].some(o => o.value === expense.category)) return; // category was removed
        categorySelect.value = expense.category;
        let subCategories = [];
        try {
            const response = await fetch(`/subcategories?category=${encodeURIComponent(expense.category)}`);
            if (response.ok) subCategories = await response.json();
        } catch (e) { /* keep "None" */ }
        subCategorySelect.innerHTML = '<option value="">None</option>' +
            subCategories.map(sc => `<option value="${escapeHTML(sc)}">${escapeHTML(sc)}</option>`).join('');
        subCategorySelect.value = subCategories.includes(expense.subCategory) ? expense.subCategory : '';
    }

    input.setAttribute('autocomplete', 'off');
    // "-" is the form's default name: clear it while editing instead of selecting it
    // (a programmatic selection pops up the copy/paste menu on phones), restore if left empty
    input.addEventListener('focus', () => {
        if (input.value === '-') input.value = '';
        render(matches(input.value));
    });
    input.addEventListener('input', () => render(matches(input.value)));
    input.addEventListener('blur', () => {
        hide();
        if (!input.value.trim()) input.value = '-';
    });
    input.addEventListener('keydown', e => {
        if (dropdown.style.display !== 'block') return;
        if (e.key === 'ArrowDown') { e.preventDefault(); highlight(active + 1); }
        else if (e.key === 'ArrowUp') { e.preventDefault(); highlight(active - 1); }
        else if (e.key === 'Enter' && active >= 0) { e.preventDefault(); pick(active); }
        else if (e.key === 'Escape') { hide(); }
    });
}

// Categorical palette for charts where each color must identify one entity.
// Validated (lightness band, chroma, CVD and normal-vision separation) against
// this app's surfaces: light #faecdd, dark #101f3b. Assign slots in this order;
// never cycle them - fold the rest into "Other".
const categoricalPalettes = {
    light: ['#257de0', '#f47230', '#00b894', '#f2a600', '#ee7fac', '#008a17', '#6a4ce2', '#ec4647'],
    dark:  ['#338ced', '#e76624', '#00a888', '#d28e05', '#e24d8b', '#0aac23', '#9887ef', '#eb6263'],
};
const otherSliceColors = { light: '#b3a596', dark: '#5a6782' };

function isDarkTheme() {
    const bg = getComputedStyle(document.documentElement).getPropertyValue('--bg-primary').trim();
    const hex = bg.replace('#', '');
    if (hex.length !== 6) return window.matchMedia('(prefers-color-scheme: dark)').matches;
    const [r, g, b] = [0, 2, 4].map(i => parseInt(hex.slice(i, i + 2), 16) / 255);
    return (0.2126 * r + 0.7152 * g + 0.0722 * b) < 0.5;
}

function chartPalette() {
    const mode = isDarkTheme() ? 'dark' : 'light';
    return { slots: categoricalPalettes[mode], other: otherSliceColors[mode] };
}

// Colors for names ranked by size (largest first): the top names get their own
// slot; if there are more names than slots, the last slot becomes "Other".
function assignRankedColors(rankedNames) {
    const { slots, other } = chartPalette();
    const ownColors = rankedNames.length <= slots.length ? rankedNames.length : slots.length - 1;
    const colors = {};
    rankedNames.forEach((name, i) => { colors[name] = i < ownColors ? slots[i] : other; });
    return { colors, ownColors, other };
}
