(() => {
    const mount = document.getElementById('swagger-ui');
    if (!mount || !window.SwaggerUIBundle || !window.SwaggerUIStandalonePreset) return;

    const labelGeneratedControls = () => {
        const selector = mount.querySelector('#servers');
        if (selector) selector.setAttribute('aria-labelledby', 'openapi-heading');
        mount.querySelectorAll('.expand-operation').forEach((button) => {
            const label = button.getAttribute('aria-expanded') === 'true'
                ? mount.dataset.collapseLabel
                : mount.dataset.expandLabel;
            if (label && button.getAttribute('aria-label') !== label) button.setAttribute('aria-label', label);
            if (label && button.title !== label) button.title = label;
        });
    };
    const generatedControlObserver = new MutationObserver(labelGeneratedControls);
    generatedControlObserver.observe(mount, { attributes: true, attributeFilter: ['aria-expanded'], childList: true, subtree: true });
    labelGeneratedControls();

    window.SwaggerUIBundle({
        url: mount.dataset.openapiUrl,
        dom_id: '#swagger-ui',
        deepLinking: false,
        validatorUrl: null,
        persistAuthorization: false,
        presets: [window.SwaggerUIBundle.presets.apis, window.SwaggerUIStandalonePreset],
        plugins: [window.SwaggerUIBundle.plugins.DownloadUrl],
        layout: 'BaseLayout',
        docExpansion: 'list',
    });
})();
