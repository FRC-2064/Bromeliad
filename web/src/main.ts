import { mount } from 'svelte';
import './app.css';

if ('serviceWorker' in navigator && window.isSecureContext) {
  window.addEventListener('load', () => {
    void navigator.serviceWorker.register('/sw.js').catch(() => {});
  });
}

const target = document.getElementById('app')!;
if (location.pathname === '/presenter' || location.pathname === '/presenter/edit') {
  void import('./presenter/Presenter.svelte').then(({ default: Presenter }) =>
    mount(Presenter, { target }),
  );
} else {
  void import('./App.svelte').then(({ default: App }) => mount(App, { target }));
}
