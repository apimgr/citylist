async function searchFetch(input) {
    const controller = new AbortController();
    const timeout = window.setTimeout(() => controller.abort(), 30000);
    try {
        return await fetch(input, { signal: controller.signal });
    } finally {
        window.clearTimeout(timeout);
    }
}

function bindSearchEnhancement() {
    const form = document.querySelector('[data-js-search-form]');
    if (!form) return;
    const type = document.getElementById('searchType');
    const query = document.getElementById('query');
    const results = document.querySelector('[data-js-results]');
    const list = document.querySelector('[data-js-results-list]');
    const loading = document.querySelector('[data-js-loading]');
    const empty = document.querySelector('[data-js-empty-state]');
    const queryLabel = document.getElementById('queryLabel');
    const queryHint = document.getElementById('queryHint');
    const submitLabel = document.getElementById('searchSubmitLabel');
    const loadingLabel = document.getElementById('loadingLabel');
    const emptyTitle = empty.querySelector('[data-js-empty-title]');
    const setType = () => {
        const zip = type.value === 'zip';
        queryLabel.textContent = zip ? form.dataset.zipLabel : form.dataset.cityLabel;
        query.placeholder = zip ? form.dataset.zipPlaceholder : form.dataset.cityPlaceholder;
        queryHint.textContent = zip ? form.dataset.zipHint : form.dataset.cityHint;
        submitLabel.textContent = zip ? form.dataset.zipSubmit : form.dataset.citySubmit;
        loadingLabel.textContent = zip ? form.dataset.zipLoading : form.dataset.cityLoading;
        emptyTitle.textContent = zip ? form.dataset.zipEmpty : form.dataset.cityEmpty;
        query.minLength = zip ? 5 : 2;
        query.maxLength = zip ? 5 : 100;
        if (zip) {
            query.inputMode = 'numeric';
            query.pattern = '[0-9]{5}';
        } else {
            query.removeAttribute('inputmode');
            query.removeAttribute('pattern');
        }
        document.querySelector('[data-js-city-filters]').hidden = zip;
    };
    type.addEventListener('change', setType);
    setType();
    window.addEventListener('popstate', () => window.location.reload());
    form.addEventListener('submit', async (event) => {
        event.preventDefault();
        const zip = type.value === 'zip';
        const params = new URLSearchParams({ q: query.value.trim(), limit: document.getElementById('limit').value });
        if (!zip && document.getElementById('country').value.trim()) params.set('country', document.getElementById('country').value.trim());
        const pageURL = new URL(form.action, window.location.href);
        pageURL.search = '';
        pageURL.searchParams.set('type', zip ? 'zip' : 'city');
        pageURL.searchParams.set('q', query.value.trim());
        if (!zip) {
            if (document.getElementById('country').value.trim()) pageURL.searchParams.set('country', document.getElementById('country').value.trim());
            pageURL.searchParams.set('limit', document.getElementById('limit').value);
        }
        window.history.pushState({ search: true }, '', pageURL);
        const base = document.querySelector('meta[name="api-base"]').content.replace(/\/$/, '');
        const url = zip ? `${base}/zipcodes/${encodeURIComponent(query.value.trim())}` : `${base}/cities/search?${params}`;
        loading.hidden = false;
        results.hidden = true;
        empty.hidden = true;
        try {
            const response = await searchFetch(url);
            const payload = await response.json();
            if (!response.ok || !payload.ok) throw new Error(form.dataset.cityErrorDetail);
            const records = zip ? (payload.data ? [payload.data] : []) : payload.data;
            const template = document.querySelector(zip ? '[data-js-zip-result-template]' : '[data-js-city-result-template]');
            if (!Array.isArray(records)) throw new Error(form.dataset.cityErrorDetail);
            if (records.length === 0) {
                emptyTitle.textContent = zip ? form.dataset.zipEmpty : form.dataset.cityEmpty;
                empty.querySelector('[data-js-empty-description]').textContent = form.dataset.noResultsDetail.replaceAll('{query}', query.value.trim());
                empty.hidden = false;
                return;
            }
            list.replaceChildren(...records.map((record) => {
                const item = template.content.firstElementChild.cloneNode(true);
                const assign = (selector, value) => { item.querySelector(selector).textContent = value; };
                if (zip) {
                    assign('[data-js-zip-city]', record.city); assign('[data-js-zip-state]', record.state);
                    assign('[data-js-zip-code]', record.zip); assign('[data-js-zip-latitude]', Number(record.lat).toFixed(4));
                    assign('[data-js-zip-longitude]', Number(record.lon).toFixed(4));
                } else {
                    assign('[data-js-city-name]', record.name); assign('[data-js-city-country]', record.country);
                    assign('[data-js-city-id]', record.id); assign('[data-js-city-latitude]', record.coord.lat.toFixed(4));
                    assign('[data-js-city-longitude]', record.coord.lon.toFixed(4));
                }
                return item;
            }));
            if (zip) {
                document.querySelector('[data-js-result-count]').textContent = form.dataset.zipFound;
            } else {
                const category = new Intl.PluralRules(document.documentElement.lang || 'en').select(records.length);
                const pattern = form.dataset[`citiesFound${category[0].toUpperCase()}${category.slice(1)}`] || form.dataset.citiesFoundOther;
                document.querySelector('[data-js-result-count]').textContent = pattern.replaceAll('{count}', String(records.length));
            }
            results.hidden = false;
        } catch (error) {
            emptyTitle.textContent = zip ? form.dataset.zipError : form.dataset.cityError;
            empty.querySelector('[data-js-empty-description]').textContent = zip ? form.dataset.zipErrorDetail : form.dataset.cityErrorDetail;
            empty.hidden = false;
        } finally {
            loading.hidden = true;
        }
    });
}
document.addEventListener('DOMContentLoaded', bindSearchEnhancement);
