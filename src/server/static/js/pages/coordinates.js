async function coordinatesFetch(input) {
    const controller = new AbortController();
    const timeout = window.setTimeout(() => controller.abort(), 30000);
    try {
        return await fetch(input, { signal: controller.signal });
    } finally {
        window.clearTimeout(timeout);
    }
}

function bindCoordinateEnhancement() {
    const form = document.querySelector('[data-js-coordinates-form]');
    if (!form) return;
    const results = document.querySelector('[data-js-results]');
    const list = document.querySelector('[data-js-results-list]');
    const loading = document.querySelector('[data-js-loading]');
    const empty = document.querySelector('[data-js-empty-state]');
    const status = document.querySelector('[data-js-location-status]');
    const statusText = status.querySelector('[data-js-location-status-text]');
    const apiBase = document.querySelector('meta[name="api-base"]').content.replace(/\/$/, '');
    window.addEventListener('popstate', () => window.location.reload());
    document.querySelector('[data-js-use-location]').addEventListener('click', () => {
        if (!navigator.geolocation) {
            statusText.textContent = form.dataset.locationUnsupported;
            status.hidden = false;
            return;
        }
        statusText.textContent = form.dataset.locationGetting;
        status.hidden = false;
        navigator.geolocation.getCurrentPosition((position) => {
            document.getElementById('lat').value = position.coords.latitude.toFixed(6);
            document.getElementById('lon').value = position.coords.longitude.toFixed(6);
            statusText.textContent = form.dataset.locationFound;
        }, (error) => {
            switch (error.code) {
                case error.PERMISSION_DENIED: statusText.textContent = form.dataset.locationDenied; break;
                case error.POSITION_UNAVAILABLE: statusText.textContent = form.dataset.locationPositionUnavailable; break;
                case error.TIMEOUT: statusText.textContent = form.dataset.locationTimeout; break;
                default: statusText.textContent = form.dataset.locationUnavailable;
            }
        }, { enableHighAccuracy: true, timeout: 10000, maximumAge: 0 });
    });
    form.addEventListener('submit', async (event) => {
        event.preventDefault();
        const latitude = document.getElementById('lat').value;
        const longitude = document.getElementById('lon').value;
        const radius = document.getElementById('radius').value;
        const limit = document.getElementById('limit').value;
        const params = new URLSearchParams({ lat: latitude, lon: longitude, radius, limit });
        const pageURL = new URL(form.action, window.location.href);
        pageURL.search = params.toString();
        window.history.pushState({ coordinates: true }, '', pageURL);
        loading.hidden = false;
        results.hidden = true;
        empty.hidden = true;
        try {
            const response = await coordinatesFetch(`${apiBase}/cities/nearby?${params}`);
            const payload = await response.json();
            if (!response.ok || !payload.ok || !Array.isArray(payload.data)) throw new Error(form.dataset.searchFailed);
            if (payload.data.length === 0) { empty.hidden = false; return; }
            const template = document.querySelector('[data-js-nearby-result-template]');
            list.replaceChildren(...payload.data.map((city) => {
                const item = template.content.firstElementChild.cloneNode(true);
                item.querySelector('[data-js-city-name]').textContent = city.name;
                item.querySelector('[data-js-city-country]').textContent = city.country;
                item.querySelector('[data-js-city-distance]').textContent = city.distance.toFixed(2);
                item.querySelector('[data-js-city-latitude]').textContent = city.coord.lat.toFixed(4);
                item.querySelector('[data-js-city-longitude]').textContent = city.coord.lon.toFixed(4);
                return item;
            }));
            const category = new Intl.PluralRules(document.documentElement.lang || 'en').select(payload.data.length);
            const pattern = form.dataset[`citiesFound${category[0].toUpperCase()}${category.slice(1)}`] || form.dataset.citiesFoundOther;
            document.querySelector('[data-js-result-count]').textContent = pattern.replaceAll('{count}', String(payload.data.length));
            results.hidden = false;
        } catch (error) {
            empty.querySelector('[data-js-empty-title]').textContent = form.dataset.searchError;
            empty.querySelector('[data-js-empty-description]').textContent = form.dataset.searchFailed;
            empty.hidden = false;
        } finally {
            loading.hidden = true;
        }
    });
}
document.addEventListener('DOMContentLoaded', bindCoordinateEnhancement);
