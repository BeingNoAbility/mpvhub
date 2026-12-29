import { render } from 'preact';
import '../shared/styles.css';
import '../shared/styles/admin.css';
import { registerLocaleMessages } from '../i18n';
import adminEn from '../i18n/locales/admin-en';
import adminZhCN from '../i18n/locales/admin-zh-CN';
import { App } from './App';

registerLocaleMessages('en', adminEn);
registerLocaleMessages('zh-CN', adminZhCN);

const root = document.getElementById('app');
if (root) {
  render(<App />, root);
}
