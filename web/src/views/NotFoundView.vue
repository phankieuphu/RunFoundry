<template>
  <div class="not-found-wrap" data-testid="not-found-page">
    <div class="not-found-card">
      <div class="code-badge" aria-hidden="true">404</div>
      <h1>Page not found</h1>
      <p class="desc">The page or run you’re looking for doesn’t exist or may have been removed.</p>
      <div class="actions">
        <RouterLink to="/" class="btn-primary" data-testid="not-found-home">Back to chat</RouterLink>
        <RouterLink to="/workflows" class="btn-secondary">Browse workflows</RouterLink>
      </div>
    </div>
  </div>
</template>

<style scoped>
.not-found-wrap {
  min-height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 2rem 1.25rem 12vh;
}
.not-found-card {
  max-width: 26rem;
  text-align: center;
  padding: 2rem 1.75rem;
  border: 1px solid var(--app-border);
  border-radius: 0.875rem;
  background: var(--app-card-bg);
  box-shadow: var(--app-shadow-sm);
}
.code-badge {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  padding: 0.25rem 0.65rem;
  margin-bottom: 0.85rem;
  border-radius: 999px;
  background: var(--app-surface);
  border: 1px solid var(--app-border);
  color: var(--app-muted);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.8rem;
  font-weight: 600;
}
h1 {
  margin: 0 0 0.45rem;
  font-size: 1.35rem;
  font-weight: 600;
}
.desc {
  margin: 0 0 1.25rem;
  font-size: 0.875rem;
  line-height: 1.5;
  color: var(--app-muted);
}
.actions {
  display: flex;
  align-items: center;
  justify-content: center;
  flex-wrap: wrap;
  gap: 0.5rem;
}
.btn-primary,
.btn-secondary {
  display: inline-flex;
  align-items: center;
  padding: 0.48rem 0.95rem;
  border-radius: 0.5rem;
  font-size: 0.84rem;
  font-weight: 500;
  text-decoration: none;
}
.btn-primary {
  background: var(--pico-primary-background);
  color: var(--pico-primary-inverse);
}
.btn-primary:hover {
  opacity: 0.9;
  color: var(--pico-primary-inverse);
}
.btn-secondary {
  border: 1px solid var(--app-border);
  background: var(--app-bg);
  color: var(--app-text);
}
.btn-secondary:hover {
  background: var(--app-surface);
  color: var(--app-text);
}
</style>
