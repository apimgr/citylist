function citylistPath(path) {
    const prefix = document.querySelector('meta[name="base-url"]')?.content.replace(/\/$/, '') || '';
    return `${prefix}/${path.replace(/^\/+/, '')}`;
}

function syncOfflineVariant(registration) {
    const variant = document.querySelector('meta[name="offline-variant"]')?.content;
    if (!variant) return;
    (registration?.active || navigator.serviceWorker?.controller)?.postMessage({ type: 'OFFLINE_VARIANT', variant });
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

function configuredToastDuration(type) {
    const name = type === 'warning' ? 'toast-warning-duration' : 'toast-duration';
    const seconds = Number.parseInt(document.body.getAttribute(`data-${name}`) || '0', 10);
    return Number.isFinite(seconds) && seconds > 0 ? seconds * 1000 : 0;
}

async function showToast(message, type = 'info', duration) {
    duration ??= configuredToastDuration(type);
    let container = document.getElementById('toast-container');
    if (!container) {
        container = document.createElement('div');
        container.id = 'toast-container';
        container.setAttribute('aria-label', document.body.dataset.notificationsLabel);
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
    close.setAttribute('aria-label', document.body.dataset.dismissLabel);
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

function closeCookiePreferences() {
    const dialog = document.getElementById('cookie-preferences-modal');
    if (dialog?.open) dialog.close();
}

function bindConsentFormSubmissions() {
    document.querySelectorAll('#cookie-consent form[data-consent-choice], #cookie-preferences-modal form[data-consent-save]').forEach((form) => {
        form.addEventListener('submit', async (event) => {
            if (new URL(form.action, window.location.href).origin !== window.location.origin) return;
            event.preventDefault();
            try {
                const response = await citylistFetch(form.action, {
                    method: 'POST',
                    body: new FormData(form),
                    credentials: 'same-origin',
                    headers: { Accept: 'text/html' },
                });
                if (!response.ok) {
                    HTMLFormElement.prototype.submit.call(form);
                    return;
                }
                window.location.reload();
            } catch {
                HTMLFormElement.prototype.submit.call(form);
            }
        });
    });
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
}

async function showUpdateNotification(registration) {
    if (document.querySelector('[data-js-update-banner]')) return;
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
    label.textContent = (formIsDirty ? document.body.dataset.updateAvailableDirty : document.body.dataset.updateAvailable);
    const updateButton = document.createElement('button');
    updateButton.className = 'btn btn-primary';
    updateButton.textContent = document.body.dataset.updateNow;
    const laterButton = document.createElement('button');
    laterButton.className = 'btn btn-secondary';
    laterButton.textContent = document.body.dataset.laterLabel;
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
    const banner = document.createElement('div');
    banner.className = 'site-banner site-banner-info';
    banner.dataset.jsInstallBanner = '';
    banner.setAttribute('role', 'status');
    const label = document.createElement('span');
    label.textContent = manual ? document.body.dataset.installInstructions : document.body.dataset.installApp;
    banner.append(label);
    if (!manual && deferredInstallPrompt) {
        const installButton = document.createElement('button');
        installButton.className = 'btn btn-primary';
        installButton.textContent = document.body.dataset.installApp;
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
    closeButton.textContent = document.body.dataset.dismissLabel;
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
    button.textContent = document.body.dataset.copiedText;
    window.setTimeout(() => { button.textContent = document.body.dataset.copyText; }, 2000);
});

document.addEventListener('DOMContentLoaded', () => {
    window.clearTimeout(bootWatchdog);
    void storeOfflinePageStrings();
    bindConsentControls();
    bindConsentFormSubmissions();
    bindNavigation();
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
