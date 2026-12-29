import { render } from 'preact';
import '../shared/styles.css';
import { App } from './App';
import { hydrateCompanionCookiePrefs } from './api';

hydrateCompanionCookiePrefs();

const root = document.getElementById('app');
if (root) {
  render(<App />, root);
}
