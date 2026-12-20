function citylistPath(path) {
    const prefix = document.querySelector('meta[name="base-url"]')?.content.replace(/\/$/, '') || '';
    return `${prefix}/${path.replace(/^\/+/, '')}`;
}

function syncOfflineVariant(registration) {
    const theme = [...document.documentElement.classList].find((name) => name.startsWith('theme-'))?.slice(6) || 'dark';
    const variant = { theme, lang: document.documentElement.lang || navigator.language || 'en', consent: document.cookie.match(/(?:^|;\s*)cookie_consent=([^;]+)/)?.[1] || '' };
    (registration?.active || navigator.serviceWorker?.controller)?.postMessage({ type: 'CITYLIST_VARIANT', variant });
}

let buildUpdateDetected = false;

async function citylistFetch(input, options = {}) {
    const controller = new AbortController();
    const timeout = window.setTimeout(() => controller.abort(), 30000);
    const externalSignal = options.signal;
    const abortFromExternal = () => controller.abort();
    if (externalSignal) {
        if (externalSignal.aborted) controller.abort();
        else externalSignal.addEventListener('abort', abortFromExternal, { once: true });
    }
    try {
        const response = await fetch(input, { ...options, signal: controller.signal });
        const renderedBuild = document.body.dataset.buildStamp;
        const responseBuild = response.headers.get('X-Build');
        if (renderedBuild && responseBuild && renderedBuild !== responseBuild && !buildUpdateDetected) {
            buildUpdateDetected = true;
            window.setTimeout(() => showUpdateNotification(null), 0);
        }
        return response;
    } finally {
        window.clearTimeout(timeout);
        externalSignal?.removeEventListener('abort', abortFromExternal);
    }
}
window.citylistFetch = citylistFetch;

let clientMessages = {};

async function loadClientTranslations() {
    const language = document.documentElement.lang || 'en';
    const stylesheet = document.querySelector('link[rel="stylesheet"][href*="/static/css/common.css"]');
    let stamp = '';
    try {
        stamp = new URL(stylesheet.href, window.location.href).searchParams.get('v') || '';
    } catch {
        stamp = '';
    }
    const url = new URL(citylistPath(`/locales/${encodeURIComponent(language)}.json`), window.location.href);
    if (stamp) url.searchParams.set('v', stamp);
    try {
        const response = await citylistFetch(url, { cache: 'no-cache' });
        if (!response.ok) return {};
        return (await response.json()).messages || {};
    } catch {
        return {};
    }
}

let clientTranslationsReady;
const fallbackClientTranslations = {
    install_app: 'Install Citylist',
    install_instructions: 'To install Citylist, use your browser menu and select Add to Home Screen.',
    update_available: 'A new version is available',
    update_available_dirty: 'Update available - reload when ready',
    update_now: 'Update Now',
    later: 'Later',
    dismiss: 'Dismiss',
    'pwa.page_unavailable': 'Page unavailable',
    'pwa.reload_page': 'Please reload this page.',
};

function offlinePageStrings() {
    try {
        const element = document.getElementById('offline-strings');
        return element ? JSON.parse(element.textContent) : null;
    } catch {
        return null;
    }
}

async function storeOfflinePageStrings() {
    const values = offlinePageStrings();
    if (!values || !('caches' in window)) return;
    try {
        const cache = await caches.open('citylist-offline-strings');
        await cache.put('/offline-strings.json', new Response(JSON.stringify(values), {
            headers: { 'Content-Type': 'application/json' },
        }));
    } catch {
        // Offline page text is an enhancement; the worker has English defaults.
    }
}

function clientText(key) {
    const value = key.includes('.')
        ? key.split('.').reduce((messages, part) => messages?.[part], clientMessages)
        : clientMessages.pwa?.[key];
    return value || fallbackClientTranslations[key] || key;
}

function clientPlural(key, count, values = {}) {
    const forms = key.split('.').reduce((messages, part) => messages?.[part], clientMessages);
    const category = new Intl.PluralRules(document.documentElement.lang || 'en').select(count);
    const message = forms?.[category] || forms?.other || key;
    return message.replace(/\{([^}]+)\}/g, (match, name) => values[name] ?? match);
}

function getClientTranslations() {
    if (!clientTranslationsReady) clientTranslationsReady = loadClientTranslations();
    return clientTranslationsReady;
}

function configuredToastDuration(type) {
    const name = type === 'warning' ? 'toast-warning-duration' : 'toast-duration';
    const seconds = Number.parseInt(document.body.getAttribute(`data-${name}`) || '0', 10);
    return Number.isFinite(seconds) && seconds > 0 ? seconds * 1000 : 0;
}

async function showToast(message, type = 'info', duration) {
    duration ??= configuredToastDuration(type);
    clientMessages = await getClientTranslations();
    let container = document.getElementById('toast-container');
    if (!container) {
        container = document.createElement('div');
        container.id = 'toast-container';
        container.setAttribute('aria-label', clientText('pwa.notifications'));
        document.body.appendChild(container);
    }
    container.classList.add('toast-container');
    const toast = document.createElement('div');
    toast.className = `toast toast-${type}`;
    toast.setAttribute('role', 'alert');
    toast.setAttribute('aria-live', 'polite');
    const icon = document.createElement('span');
    icon.className = 'toast-icon';
    icon.setAttribute('aria-hidden', 'true');
    icon.textContent = type === 'error' ? '✗' : 'ℹ';
    const text = document.createElement('span');
    text.className = 'toast-message';
    text.textContent = message;
    const close = document.createElement('button');
    close.className = 'toast-close';
    close.type = 'button';
    close.setAttribute('aria-label', clientText('pwa.dismiss'));
    close.textContent = '×';
    close.addEventListener('click', () => toast.remove());
    toast.addEventListener('click', (event) => {
        if (event.target === toast) toast.remove();
    });
    toast.append(icon, text, close);
    container.prepend(toast);
    while (container.children.length > 5) container.lastElementChild.remove();
    if (duration > 0) {
        const timer = window.setTimeout(() => toast.remove(), duration);
        toast.addEventListener('mouseenter', () => window.clearTimeout(timer), { once: true });
    }
}

async function showToastForKey(key) {
    clientMessages = await getClientTranslations();
    await showToast(clientText(key), 'error', 0);
}

document.addEventListener('keydown', (event) => {
    if (event.key !== 'Escape') return;
    document.getElementById('toast-container')?.firstElementChild?.remove();
});

const bootWatchdog = window.setTimeout(async () => {
    let recovered = false;
    try {
        recovered = sessionStorage.getItem('citylist_recovered') === 'true';
        if (!recovered) sessionStorage.setItem('citylist_recovered', 'true');
    } catch {
        recovered = true;
    }
    if (recovered) {
        const strings = offlinePageStrings() || {
            title: 'Offline', heading: 'You are offline',
            message: 'This page could not be loaded and no cached copy is available. Check your connection and try again.',
            reload: 'Reload',
        };
        const title = strings.title;
        document.title = title;
        const main = document.createElement('main');
        const heading = document.createElement('h1');
        heading.textContent = strings.heading;
        const message = document.createElement('p');
        message.textContent = strings.message;
        const reload = document.createElement('a');
        reload.href = window.location.href;
        reload.textContent = strings.reload;
        main.append(heading, message, reload);
        document.body.replaceChildren(main);
        return;
    }
    try {
        const registrations = await navigator.serviceWorker?.getRegistrations() || [];
        await Promise.all(registrations.map((registration) => registration.unregister()));
        const cacheNames = await caches.keys();
        await Promise.all(cacheNames.map((name) => caches.delete(name)));
    } catch {
        // Reload still gives the server a chance to deliver fresh HTML and assets.
    }
    window.location.reload();
}, 10000);

function escapeHtml(text) {
    const div = document.createElement('div');
    div.textContent = text;
    return div.innerHTML;
}

function readConsentCookie() {
    const match = document.cookie.match(/(?:^|;\s*)cookie_consent=([^;]+)/);
    if (!match) return null;
    try {
        return JSON.parse(decodeURIComponent(match[1].replace(/\+/g, ' ')));
    } catch {
        return null;
    }
}

function writeConsentCookie(consent) {
    const secure = window.location.protocol === 'https:' ? '; Secure' : '';
    document.cookie = `cookie_consent=${encodeURIComponent(JSON.stringify(consent))}; path=/; max-age=31536000; SameSite=Lax${secure}`;
}

function clearCookie(name) {
    const secure = window.location.protocol === 'https:' ? '; Secure' : '';
    document.cookie = `${name}=; path=/; max-age=0; SameSite=Lax${secure}`;
}

function clearPreferenceCookies() {
    clearCookie('theme');
    clearCookie('lang');
    document.cookie.split(';').forEach((entry) => {
        const name = entry.trim().split('=', 1)[0];
        if (name.startsWith('citylist_pref_')) clearCookie(name);
    });
}

function closeCookiePreferences() {
    const dialog = document.getElementById('cookie-preferences-modal');
    if (dialog?.open) dialog.close();
}

function saveAndApplyConsent(consent) {
    writeConsentCookie(consent);
    if (!consent.preferences) {
        clearPreferenceCookies();
    }
    document.getElementById('cookie-consent')?.remove();
    closeCookiePreferences();
}

function bindConsentControls() {
    document.querySelectorAll('[data-action="cookie-preferences"]').forEach((control) => {
        control.addEventListener('click', (event) => {
            const dialog = document.getElementById('cookie-preferences-modal');
            if (!dialog?.showModal) return;
            event.preventDefault();
            dialog.showModal();
        });
    });

    document.querySelectorAll('[data-action="close-cookie-preferences"]').forEach((control) => {
        control.addEventListener('click', closeCookiePreferences);
    });

    document.querySelectorAll('[data-consent-choice]').forEach((form) => {
        form.addEventListener('submit', (event) => {
            event.preventDefault();
            const choice = form.elements.choice.value;
            const accepted = choice === 'accept';
            saveAndApplyConsent({
                essential: true,
                preferences: accepted,
                analytics: accepted,
                timestamp: Math.floor(Date.now() / 1000),
            });
        });
    });

    document.querySelectorAll('[data-consent-save]').forEach((form) => {
        form.addEventListener('submit', (event) => {
            event.preventDefault();
            saveAndApplyConsent({
                essential: true,
                preferences: form.elements.preferences.checked,
                analytics: form.elements.analytics.checked,
                timestamp: Math.floor(Date.now() / 1000),
            });
        });
    });

    document.querySelectorAll('[data-ccpa-form]').forEach((form) => {
        form.addEventListener('submit', (event) => {
            const optOut = form.elements.choice.checked;
            if (!optOut) return;
            event.preventDefault();
            const secure = window.location.protocol === 'https:' ? '; Secure' : '';
            document.cookie = `ccpa_opt_out=true; path=/; max-age=31536000; SameSite=Lax${secure}`;
            saveAndApplyConsent({
                essential: true,
                preferences: false,
                analytics: false,
                timestamp: Math.floor(Date.now() / 1000),
            });
        });
    });

    const consent = readConsentCookie();
    if (!consent?.preferences) clearPreferenceCookies();
}

function formatNumber(num) {
    return num.toString().replace(/\B(?=(\d{3})+(?!\d))/g, ',');
}

function bindSearchPage() {
    const searchForm = document.querySelector('[data-js-search-form]');
    if (!searchForm) return;
    const typeSelect = document.getElementById('searchType');
    const queryInput = document.getElementById('query');
    const queryLabel = document.getElementById('queryLabel');
    const queryHint = document.getElementById('queryHint');
    const cityFilters = document.querySelector('[data-js-city-filters]');
    const submitLabel = document.getElementById('searchSubmitLabel');
    const loadingLabel = document.getElementById('loadingLabel');
    const loading = document.querySelector('[data-js-loading]');
    const results = document.querySelector('[data-js-results]');
    const resultsList = document.querySelector('[data-js-results-list]');
    const resultCount = document.querySelector('[data-js-result-count]');
    const emptyState = document.querySelector('[data-js-empty-state]');
    const emptyTitle = emptyState.querySelector('[data-js-empty-title]');
    const emptyDescription = emptyState.querySelector('[data-js-empty-description]');
    const setSearchType = () => {
        const isZIP = typeSelect.value === 'zip';
        queryLabel.textContent = isZIP ? searchForm.dataset.zipLabel : searchForm.dataset.cityLabel;
        queryInput.placeholder = isZIP ? searchForm.dataset.zipPlaceholder : searchForm.dataset.cityPlaceholder;
        queryHint.textContent = isZIP ? searchForm.dataset.zipHint : searchForm.dataset.cityHint;
        submitLabel.textContent = isZIP ? searchForm.dataset.zipSubmit : searchForm.dataset.citySubmit;
        loadingLabel.textContent = isZIP ? searchForm.dataset.zipLoading : searchForm.dataset.cityLoading;
        emptyTitle.textContent = isZIP ? searchForm.dataset.zipEmpty : searchForm.dataset.cityEmpty;
        cityFilters.hidden = isZIP;
        if (isZIP) {
            queryInput.removeAttribute('minlength');
            queryInput.maxLength = 5;
            queryInput.inputMode = 'numeric';
            queryInput.pattern = '[0-9]{5}';
        } else {
            queryInput.minLength = 2;
            queryInput.maxLength = 100;
            queryInput.removeAttribute('inputmode');
            queryInput.removeAttribute('pattern');
        }
    };
    typeSelect.addEventListener('change', setSearchType);
    setSearchType();
    searchForm.addEventListener('submit', async (event) => {
        event.preventDefault();
        const query = queryInput.value.trim();
        const isZIP = typeSelect.value === 'zip';
        const country = document.getElementById('country').value.trim().toUpperCase();
        const limit = document.getElementById('limit').value;
        if (isZIP && !/^\d{5}$/.test(query)) {
            emptyTitle.textContent = searchForm.dataset.zipError;
            emptyDescription.textContent = searchForm.dataset.zipErrorDetail;
            emptyState.hidden = false;
            results.hidden = true;
            return;
        }
        loading.hidden = false;
        results.hidden = true;
        emptyState.hidden = true;
        try {
            const apiBase = document.querySelector('meta[name="api-base"]')?.content.replace(/\/$/, '') || citylistPath('/api/v1');
            let url;
            if (isZIP) {
                url = `${apiBase}/zipcodes/${encodeURIComponent(query)}`;
            } else {
                url = `${apiBase}/cities/search?q=${encodeURIComponent(query)}&limit=${encodeURIComponent(limit)}`;
                if (country) url += `&country=${encodeURIComponent(country)}`;
            }
            const response = await citylistFetch(url);
            const payload = await response.json();
            if (!response.ok || !payload.ok) throw new Error(payload.message || searchForm.dataset.cityErrorDetail);
            if (!isZIP && !Array.isArray(payload.data)) throw new Error(searchForm.dataset.cityErrorDetail);
            loading.hidden = true;
            const data = isZIP ? (payload.data ? [payload.data] : []) : payload.data;
            if (data.length === 0) {
                emptyTitle.textContent = isZIP ? searchForm.dataset.zipEmpty : searchForm.dataset.cityEmpty;
                emptyDescription.textContent = searchForm.dataset.cityErrorDetail;
                emptyState.hidden = false;
                return;
            }
            results.hidden = false;
            clientMessages = await getClientTranslations();
            resultCount.textContent = isZIP ? searchForm.dataset.zipLabel : clientPlural('plurals.cities_found', data.length, { count: data.length });
            resultsList.innerHTML = isZIP ? data.map((record) => `
                <article class="section-card">
                    <header><h3>${escapeHtml(record.city)}</h3><span class="badge badge-neutral">${escapeHtml(record.state)}</span></header>
                    <dl class="info-list">
                        <dt class="info-label">${escapeHtml(searchForm.dataset.zipLabel)}</dt><dd class="info-value">${escapeHtml(record.zip)}</dd>
                        <dt class="info-label">${escapeHtml(searchForm.dataset.latitudeLabel)}</dt><dd class="info-value">${Number(record.lat).toFixed(4)}</dd>
                        <dt class="info-label">${escapeHtml(searchForm.dataset.longitudeLabel)}</dt><dd class="info-value">${Number(record.lon).toFixed(4)}</dd>
                    </dl>
                </article>`).join('') : data.map((city) => `
                <article class="section-card">
                    <header><h3>${escapeHtml(city.name)}</h3><span class="badge badge-neutral">${escapeHtml(city.country)}</span></header>
                    <dl class="info-list">
                        <dt class="info-label">${escapeHtml(clientText('results.city_id'))}</dt><dd class="info-value">${city.id}</dd>
                        <dt class="info-label">${escapeHtml(clientText('results.latitude'))}</dt><dd class="info-value">${city.coord.lat.toFixed(4)}</dd>
                        <dt class="info-label">${escapeHtml(clientText('results.longitude'))}</dt><dd class="info-value">${city.coord.lon.toFixed(4)}</dd>
                    </dl>
                </article>`).join('');
        } catch (error) {
            loading.hidden = true;
            emptyTitle.textContent = isZIP ? searchForm.dataset.zipEmpty : searchForm.dataset.cityError;
            emptyDescription.textContent = error.message || (isZIP ? searchForm.dataset.zipErrorDetail : searchForm.dataset.cityErrorDetail);
            emptyState.hidden = false;
        }
    });
    document.getElementById('query')?.focus();
}

function bindCoordinatesPage() {
    const coordForm = document.querySelector('[data-js-coordinates-form]');
    if (!coordForm) return;
    const useLocationBtn = document.querySelector('[data-js-use-location]');
    const locationStatus = document.querySelector('[data-js-location-status]');
    const loading = document.querySelector('[data-js-loading]');
    const results = document.querySelector('[data-js-results]');
    const resultsList = document.querySelector('[data-js-results-list]');
    const resultCount = document.querySelector('[data-js-result-count]');
    const emptyState = document.querySelector('[data-js-empty-state]');
    useLocationBtn?.addEventListener('click', async () => {
        clientMessages = await getClientTranslations();
        if (!navigator.geolocation) {
            showToastForKey('coordinates.geolocation_unsupported');
            return;
        }
        locationStatus.hidden = false;
        locationStatus.querySelector('[data-js-location-status-text]').textContent = clientText('coordinates.getting_location');
        navigator.geolocation.getCurrentPosition((position) => {
            document.getElementById('lat').value = position.coords.latitude.toFixed(6);
            document.getElementById('lon').value = position.coords.longitude.toFixed(6);
            locationStatus.querySelector('[data-js-location-status-text]').textContent = clientText('coordinates.location_found');
            setTimeout(() => { locationStatus.hidden = true; }, 2000);
        }, (error) => {
            locationStatus.hidden = true;
            let key = 'coordinates.location_unavailable';
            switch (error.code) {
                case error.PERMISSION_DENIED: key = 'coordinates.location_denied'; break;
                case error.POSITION_UNAVAILABLE: key = 'coordinates.location_position_unavailable'; break;
                case error.TIMEOUT: key = 'coordinates.location_timeout'; break;
            }
            showToastForKey(key);
        }, { enableHighAccuracy: true, timeout: 10000, maximumAge: 0 });
    });
    coordForm.addEventListener('submit', async (event) => {
        event.preventDefault();
        const latitude = parseFloat(document.getElementById('lat').value);
        const longitude = parseFloat(document.getElementById('lon').value);
        const radius = document.getElementById('radius').value;
        const limit = document.getElementById('limit').value;
        loading.hidden = false;
        results.hidden = true;
        emptyState.hidden = true;
        try {
            const url = `${citylistPath('/api/v1/cities/nearby')}?lat=${latitude}&lon=${longitude}&radius=${radius}&limit=${limit}`;
            const response = await citylistFetch(url);
            const payload = await response.json();
            if (!response.ok || !payload.ok || !Array.isArray(payload.data)) throw new Error(payload.message || clientText('coordinates.location_request_failed'));
            loading.hidden = true;
            if (payload.data.length === 0) {
                emptyState.hidden = false;
                return;
            }
            results.hidden = false;
            clientMessages = await getClientTranslations();
            resultCount.textContent = clientText('coordinates.nearby_result_count').replace('{count}', payload.data.length).replace('{radius}', radius);
            resultsList.innerHTML = payload.data.map((city) => `
                <article class="section-card">
                    <header><h3>${escapeHtml(city.name)}</h3><span class="badge badge-neutral">${escapeHtml(city.country)}</span></header>
                    <dl class="info-list">
                        <dt class="info-label">${escapeHtml(clientText('results.distance'))}</dt><dd class="info-value">${city.distance.toFixed(2)} km</dd>
                        <dt class="info-label">${escapeHtml(clientText('results.latitude'))}</dt><dd class="info-value">${city.coord.lat.toFixed(4)}</dd>
                        <dt class="info-label">${escapeHtml(clientText('results.longitude'))}</dt><dd class="info-value">${city.coord.lon.toFixed(4)}</dd>
                    </dl>
                </article>`).join('');
        } catch (error) {
            loading.hidden = true;
            console.error('Search error:', error);
            clientMessages = await getClientTranslations();
            emptyState.querySelector('[data-js-empty-title]').textContent = clientText('coordinates.search_error');
            emptyState.querySelector('[data-js-empty-description]').textContent = clientText('coordinates.location_request_failed');
            emptyState.hidden = false;
        }
    });
}

async function showUpdateNotification(registration) {
    if (document.querySelector('[data-js-update-banner]')) return;
    clientMessages = await getClientTranslations();
    const banner = document.createElement('div');
    banner.className = 'site-banner site-banner-info';
    banner.dataset.jsUpdateBanner = '';
    banner.setAttribute('role', 'status');
    const label = document.createElement('span');
    const formIsDirty = [...document.forms].some((form) => [...form.elements].some((field) => {
        if (field.disabled || !field.name) return false;
        if (field.type === 'checkbox' || field.type === 'radio') return field.checked !== field.defaultChecked;
        return field.value !== field.defaultValue;
    }));
    label.textContent = clientText(formIsDirty ? 'update_available_dirty' : 'update_available');
    const updateButton = document.createElement('button');
    updateButton.className = 'btn btn-primary';
    updateButton.textContent = clientText('update_now');
    const laterButton = document.createElement('button');
    laterButton.className = 'btn btn-secondary';
    laterButton.textContent = clientText('later');
    laterButton.addEventListener('click', () => banner.remove());
    updateButton.addEventListener('click', () => registration ? updateApp(registration) : reloadOnce());
    banner.append(label, updateButton, laterButton);
    (document.querySelector('[data-js-banner-region]') || document.body).appendChild(banner);
}

let deferredInstallPrompt;

function isInstalledApp() {
    return window.matchMedia('(display-mode: standalone)').matches || window.navigator.standalone === true;
}

function hideInstallButton() {
    document.querySelector('[data-js-install-banner]')?.remove();
}

async function showInstallButton(manual = false) {
    if (isInstalledApp() || document.querySelector('[data-js-install-banner]')) return;
    clientMessages = await getClientTranslations();
    const banner = document.createElement('div');
    banner.className = 'site-banner site-banner-info';
    banner.dataset.jsInstallBanner = '';
    banner.setAttribute('role', 'status');
    const label = document.createElement('span');
    label.textContent = manual ? clientText('install_instructions') : clientText('install_app');
    banner.append(label);
    if (!manual && deferredInstallPrompt) {
        const installButton = document.createElement('button');
        installButton.className = 'btn btn-primary';
        installButton.textContent = clientText('install_app');
        installButton.addEventListener('click', async () => {
            try {
                await deferredInstallPrompt.prompt();
                await deferredInstallPrompt.userChoice;
            } finally {
                deferredInstallPrompt = null;
                hideInstallButton();
            }
        });
        banner.append(installButton);
    }
    const closeButton = document.createElement('button');
    closeButton.className = 'btn btn-secondary';
    closeButton.textContent = clientText('dismiss');
    closeButton.addEventListener('click', hideInstallButton);
    banner.append(closeButton);
    (document.querySelector('[data-js-banner-region]') || document.body).appendChild(banner);
}

window.addEventListener('beforeinstallprompt', (event) => {
    event.preventDefault();
    deferredInstallPrompt = event;
    showInstallButton();
});

window.addEventListener('appinstalled', () => {
    hideInstallButton();
    deferredInstallPrompt = null;
});

let updateAccepted = false;
let reloading = false;

function reloadOnce() {
    if (reloading) return;
    reloading = true;
    window.location.reload();
}

function updateApp(registration) {
    updateAccepted = true;
    if (registration.waiting) {
        registration.waiting.postMessage({ type: 'SKIP_WAITING' });
        window.setTimeout(reloadOnce, 5000);
    } else {
        reloadOnce();
    }
}

function bindServiceWorkerUpdates(registration) {
    syncOfflineVariant(registration);
    navigator.serviceWorker.addEventListener('controllerchange', () => {
        syncOfflineVariant(registration);
        if (updateAccepted) reloadOnce();
    });
    if (registration.waiting && navigator.serviceWorker.controller) {
        updateApp(registration);
    }
    registration.addEventListener('updatefound', () => {
        const installing = registration.installing;
        if (!installing) return;
        installing.addEventListener('statechange', () => {
            if (installing.state === 'installed' && navigator.serviceWorker.controller) {
                showUpdateNotification(registration);
            }
        });
    });
    const checkForUpdate = () => registration.update().catch(() => {});
    checkForUpdate();
    document.addEventListener('visibilitychange', () => {
        if (document.visibilityState === 'visible') checkForUpdate();
    });
    window.addEventListener('online', checkForUpdate);
    window.setInterval(checkForUpdate, 60 * 60 * 1000);
}

async function removeServiceWorkers() {
    try {
        const registrations = await navigator.serviceWorker.getRegistrations();
        const scope = new URL(citylistPath('/'), window.location.origin).href;
        await Promise.all(registrations.filter((registration) => registration.scope === scope).map((registration) => registration.unregister()));
        const names = await caches.keys();
        await Promise.all(names.filter((name) => name.startsWith('citylist-')).map((name) => caches.delete(name)));
    } catch {
        // Storage may be unavailable; the page remains usable without a worker.
    }
}

function bindNavigation() {
    const toggle = document.getElementById('nav-toggle');
    const panel = document.getElementById('nav-panel');
    const header = document.querySelector('.site-header');
    const links = header?.querySelector('.nav-links');
    if (!toggle || !panel || !header || !links) return;
    const panelLinks = [...panel.querySelectorAll('a[href]')];
    if (panelLinks.length === 0) return;

    panel.inert = !toggle.checked;
    toggle.addEventListener('change', () => {
        panel.inert = !toggle.checked;
        if (toggle.checked) {
            panelLinks[0].focus();
        } else {
            toggle.focus();
        }
    });

    document.addEventListener('keydown', (event) => {
        if (!toggle.checked) return;
        if (event.key === 'Escape') {
            event.preventDefault();
            toggle.checked = false;
            toggle.dispatchEvent(new Event('change', { bubbles: true }));
            return;
        }
        if (event.key !== 'Tab' || !panel.contains(document.activeElement)) return;
        const focusable = [...panel.querySelectorAll('a[href], button:not([disabled]), [tabindex="0"]')]
            .filter((element) => !element.hidden && element.getAttribute('aria-hidden') !== 'true');
        if (focusable.length === 0) return;
        const first = focusable[0];
        const last = focusable[focusable.length - 1];
        if (event.shiftKey && document.activeElement === first) {
            event.preventDefault();
            last.focus();
        } else if (!event.shiftKey && document.activeElement === last) {
            event.preventDefault();
            first.focus();
        }
    });

    const updateOverflow = () => {
        const collapsed = window.innerWidth >= 768 && links.scrollWidth > links.clientWidth + 1;
        document.documentElement.classList.toggle('nav-collapsed', collapsed);
    };
    updateOverflow();
    window.addEventListener('resize', updateOverflow, { passive: true });
}

document.addEventListener('click', async (event) => {
    const button = event.target.closest('[data-copy]');
    if (!button) return;
    const code = button.closest('.code-block')?.querySelector('pre')?.textContent;
    if (!code || !navigator.clipboard) return;
    await navigator.clipboard.writeText(code);
    clientMessages = await getClientTranslations();
    button.textContent = clientText('common.copied');
    window.setTimeout(() => { button.textContent = clientText('common.copy'); }, 2000);
});

document.addEventListener('DOMContentLoaded', () => {
    window.clearTimeout(bootWatchdog);
    void storeOfflinePageStrings();
    document.querySelectorAll('.stat-value').forEach((element) => {
        const value = parseInt(element.textContent.replace(/,/g, ''), 10);
        if (!Number.isNaN(value)) element.textContent = formatNumber(value);
    });
    bindConsentControls();
    bindNavigation();
    bindSearchPage();
    bindCoordinatesPage();
    const isIOS = /iPad|iPhone|iPod/.test(window.navigator.userAgent) && !window.navigator.MSStream;
    if (isIOS && !isInstalledApp()) showInstallButton(true);
    if ('serviceWorker' in navigator) {
        window.addEventListener('load', async () => {
            const workerRequired = document.querySelector('meta[name="service-worker"][content="required"]') !== null;
            if (!isInstalledApp() && !workerRequired) {
                await removeServiceWorkers();
                return;
            }
            try {
                const registration = await navigator.serviceWorker.register(citylistPath('/sw.js'), {
                    scope: citylistPath('/'),
                    updateViaCache: 'none',
                });
                bindServiceWorkerUpdates(registration);
            } catch (error) {
                console.log('SW registration failed:', error);
            }
        });
    }
});
