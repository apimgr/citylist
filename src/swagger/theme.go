package swagger

// ThemeCSS styles Swagger UI using the shared page palette variables.
func ThemeCSS() string {
	return `
.page-swagger .swagger-ui {
  background: var(--color-bg-primary);
  color: var(--color-text-primary);
}
.page-swagger .swagger-ui .topbar {
  background: var(--color-bg-secondary);
}
.page-swagger .swagger-ui .info .title,
.page-swagger .swagger-ui .opblock-tag,
.page-swagger .swagger-ui .opblock-summary-path,
.page-swagger .swagger-ui .opblock-summary-description,
.page-swagger .swagger-ui .opblock-summary-method,
.page-swagger .swagger-ui .opblock-summary-path .nostyle span,
.page-swagger .swagger-ui span[data-path] .nostyle span,
.page-swagger .swagger-ui .info p,
.page-swagger .swagger-ui .markdown p,
.page-swagger .swagger-ui .renderedMarkdown p,
.page-swagger .swagger-ui .url,
.page-swagger .swagger-ui pre,
.page-swagger .swagger-ui .version-stamp,
.page-swagger .swagger-ui .models-control span {
  color: var(--color-text-primary);
}
.page-swagger .swagger-ui .opblock.opblock-get {
  background: color-mix(in srgb, var(--color-info) 10%, transparent);
  border-color: var(--color-info);
}
.page-swagger .swagger-ui .opblock.opblock-post {
  background: color-mix(in srgb, var(--color-success) 10%, transparent);
  border-color: var(--color-success);
}
.page-swagger .swagger-ui .opblock.opblock-put {
  background: color-mix(in srgb, var(--color-warning) 10%, transparent);
  border-color: var(--color-warning);
}
.page-swagger .swagger-ui .opblock.opblock-delete {
  background: color-mix(in srgb, var(--color-error) 10%, transparent);
  border-color: var(--color-error);
}
.page-swagger .swagger-ui input,
.page-swagger .swagger-ui textarea,
.page-swagger .swagger-ui select {
  background: var(--color-bg-primary);
  color: var(--color-text-primary);
  border: 1px solid var(--color-border);
}
.page-swagger .swagger-ui .btn {
  background: var(--color-primary);
  color: var(--color-on-primary);
}
.page-swagger .swagger-ui .opblock-summary-method {
  background: var(--color-bg-tertiary) !important;
  color: var(--color-text-primary) !important;
}
.page-swagger .swagger-ui pre,
.page-swagger .swagger-ui .servers-title,
.page-swagger .swagger-ui strong {
  background: var(--color-bg-tertiary) !important;
  color: var(--color-text-primary) !important;
}
.page-swagger .swagger-ui .opblock-summary,
.page-swagger .swagger-ui .opblock-summary-path-description-wrapper,
.page-swagger .swagger-ui .opblock-summary-path,
.page-swagger .swagger-ui .opblock-summary-description {
  min-inline-size: 0;
  max-inline-size: 100%;
  overflow-wrap: anywhere;
}
.page-swagger .swagger-ui .opblock .opblock-summary-control {
  display: flex;
  flex: 1 1 0;
  inline-size: 0;
  min-inline-size: 0;
  max-inline-size: calc(100% - var(--tap-target) - var(--tap-target));
}
.page-swagger .swagger-ui .opblock .opblock-summary .view-line-link.copy-to-clipboard {
  display: flex;
  position: static;
  top: auto;
  flex: 0 0 var(--tap-target);
  inline-size: var(--tap-target);
  block-size: var(--tap-target);
  margin: 0;
}
.page-swagger .swagger-ui .opblock .opblock-summary .view-line-link.copy-to-clipboard button {
  flex: 1 1 auto;
  inline-size: 100%;
  block-size: 100%;
  min-block-size: var(--tap-target);
}
.page-swagger .swagger-ui .opblock .opblock-control-arrow {
  flex: 0 0 var(--tap-target);
  inline-size: var(--tap-target);
  min-inline-size: var(--tap-target);
  min-block-size: var(--tap-target);
}
.page-swagger .swagger-ui .opblock button:not(.opblock-summary-control):not(.opblock-control-arrow) {
  display: inline-flex;
  flex: 0 0 auto;
  align-items: center;
  justify-content: center;
  inline-size: auto;
  min-inline-size: var(--tap-target);
}
.page-swagger .swagger-ui .info .title,
.page-swagger .swagger-ui .title,
.page-swagger .swagger-ui .version-stamp pre,
.page-swagger .swagger-ui .url,
.page-swagger .swagger-ui .info small pre,
.page-swagger .swagger-ui .info .base-url,
.page-swagger .swagger-ui .info .version-stamp,
.page-swagger .swagger-ui .info .version-stamp pre,
.page-swagger .swagger-ui .info .url,
.page-swagger .swagger-ui .info small pre,
.page-swagger .swagger-ui .info .renderedMarkdown,
.page-swagger .swagger-ui .info .renderedMarkdown p,
.page-swagger .swagger-ui .opblock .opblock-summary .opblock-summary-method,
.page-swagger .swagger-ui .opblock .opblock-summary .opblock-summary-path,
.page-swagger .swagger-ui .opblock .opblock-summary .opblock-summary-path .nostyle span,
.page-swagger .swagger-ui .opblock .opblock-summary .opblock-summary-description,
.page-swagger .swagger-ui .opblock-tag,
.page-swagger .swagger-ui .models-control span {
  color: var(--color-text-primary);
}
.page-swagger .swagger-ui a[href] {
  color: var(--color-text-primary);
  min-inline-size: var(--tap-target);
  min-block-size: var(--tap-target);
}
.page-swagger .swagger-ui :is(button, select, input, textarea) {
  min-inline-size: var(--tap-target) !important;
  min-block-size: var(--tap-target) !important;
}
.page-swagger .swagger-ui #servers {
  block-size: var(--tap-target) !important;
  min-block-size: var(--tap-target) !important;
}
.page-swagger .swagger-ui .opblock button,
.page-swagger .swagger-ui button {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  inline-size: auto;
  min-inline-size: var(--tap-target);
}
.page-swagger .swagger-ui .opblock-control-arrow,
.page-swagger .swagger-ui .expand-operation {
  min-inline-size: var(--tap-target);
}
.page-swagger .swagger-ui .opblock-summary-control:focus-visible,
.page-swagger .swagger-ui :is(a[href], button, select, input, textarea):focus-visible {
  box-shadow: var(--focus-ring);
  outline: none;
}
`
}
