import { render } from 'preact';
import '../shared/styles.css';
import { hydrateCompanionCookiePrefs } from './api';
import { App } from './App';

hydrateCompanionCookiePrefs();

const root = document.getElementById('app');
if (root) {
  render(<App />, root);
}
