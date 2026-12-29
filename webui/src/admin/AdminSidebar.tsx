import type { ComponentChildren } from 'preact';
import { useState } from 'preact/hooks';
import { LocaleSwitcher, useI18n } from '../i18n';
import {
  BrandMark,
  IconDoctor,
  IconHome,
  IconKeyboard,
  IconPhone,
  IconPower,
  IconPuzzle,
  IconSettings,
  IconSliders,
  IconStore,
} from '../shared/Icons';
import { ThemeSwitcher } from '../shared/theme';
import { type ExtensionDecl, pickExtDisplayName } from '../shared/types';
import type { AdminStatus, NavKey } from './AdminAuthGate';
import { UiModeSwitcher, useUiMode } from './uiMode';

export interface AdminSidebarProps {
  activeNav: NavKey;
  status: AdminStatus | null;
  instancesCount: number;
  activeExtensions: ExtensionDecl[];
  quitting: boolean;
  onNavigate: (nav: NavKey) => void;
  onQuit: () => void;
}

export function AdminSidebar({
  activeNav,
  status,
  instancesCount,
  activeExtensions,
  quitting,
  onNavigate,
  onQuit,
}: AdminSidebarProps) {
  const { t, locale } = useI18n();
  const { isPro } = useUiMode();
  const [runningExtsExpanded, setRunningExtsExpanded] = useState(false);

  const renderNavBtn = (
    nav: NavKey,
    icon: ComponentChildren,
    label: string,
    extra?: ComponentChildren,
    nowrap = false,
  ) => (
    <button
      type="button"
      aria-current={activeNav === nav ? 'page' : undefined}
      class={`nav-item ${activeNav === nav ? 'active' : ''}`}
      onClick={() => onNavigate(nav)}
    >
      {icon}
      <span style={nowrap ? { whiteSpace: 'nowrap' } : undefined}>{label}</span>
      {extra}
    </button>
  );

  return (
    <aside class="admin-aside">
      <div class="stack" style={{ gap: '14px' }}>
        <div class="admin-brand">
          <BrandMark size={30} />
          <div class="stack" style={{ gap: '1px', minWidth: 0 }}>
            <div style={{ fontSize: '16.5px', fontWeight: 700, letterSpacing: '-0.015em', lineHeight: 1.2 }}>
              {isPro ? 'mpvhub Studio' : 'mpvhub'}
            </div>
            <div class="small muted" style={{ fontSize: '11.5px' }}>
              {isPro ? t('admin.subtitle') : t('admin.simpleSubtitle')}
            </div>
          </div>
        </div>

        <nav class="stack" aria-label={t('admin.navLabel')} style={{ gap: '3px' }}>
          {renderNavBtn(
            'overview',
            <IconHome />,
            isPro ? t('admin.nav.overview', { count: instancesCount }) : t('admin.nav.simpleOverview'),
            !isPro && instancesCount > 0 && (
              <span class="live-dot" title={t('overview.playingCount', { count: instancesCount })} />
            ),
          )}
          {renderNavBtn(
            'doctor',
            <IconDoctor />,
            isPro ? t('admin.nav.doctor') : t('admin.nav.simpleDoctor'),
          )}
          {renderNavBtn(
            'mpvconf',
            <IconSliders />,
            isPro ? t('admin.nav.mpvconf') : t('admin.nav.simpleMpvconf'),
          )}
          {renderNavBtn(
            'shortcuts',
            <IconKeyboard />,
            isPro ? t('admin.nav.shortcuts') : t('admin.nav.simpleShortcuts'),
          )}
          {renderNavBtn('store', <IconStore />, isPro ? t('admin.nav.store') : t('admin.nav.simpleStore'))}
          {renderNavBtn(
            'companion',
            <IconPhone />,
            isPro ? t('admin.nav.companion') : t('admin.nav.simpleCompanion'),
            status?.companion?.running && (
              <span class="badge ok" style={{ marginLeft: 'auto', padding: '1px 6px', flexShrink: 0 }}>
                ON
              </span>
            ),
            true,
          )}
          {renderNavBtn(
            'settings',
            <IconSettings />,
            isPro ? t('admin.nav.settings') : t('admin.nav.simpleSettings'),
            status?.env && !status.env.mpvFound && (
              <span class="badge warn" style={{ marginLeft: 'auto', padding: '1px 6px' }}>
                !
              </span>
            ),
          )}
        </nav>

        {activeExtensions.length > 0 && (
          <div class="stack" style={{ gap: '4px', paddingTop: '10px', borderTop: '1px solid var(--border)' }}>
            {activeExtensions.length <= 3 ? (
              <>
                <div class="small muted" style={{ padding: '0 8px' }}>
                  {t('admin.nav.extensions')}
                </div>
                {activeExtensions.map((ext) => (
                  <button
                    key={ext.pluginId}
                    type="button"
                    aria-current={activeNav === `ext:${ext.pluginId}` ? 'page' : undefined}
                    class={`nav-item ${activeNav === `ext:${ext.pluginId}` ? 'active' : ''}`}
                    onClick={() => onNavigate(`ext:${ext.pluginId}`)}
                  >
                    <IconPuzzle />
                    <span>{pickExtDisplayName(ext, locale)}</span>
                    <span class="live-dot" style={{ marginLeft: 'auto' }} />
                  </button>
                ))}
              </>
            ) : (
              <>
                <button
                  type="button"
                  aria-expanded={runningExtsExpanded ? 'true' : 'false'}
                  class="nav-item"
                  onClick={() => setRunningExtsExpanded((v) => !v)}
                >
                  <IconPuzzle />
                  <span>{t('admin.nav.runningExtsCollapsed', { count: activeExtensions.length })}</span>
                  <span class="small muted" style={{ marginLeft: 'auto' }} aria-hidden="true">
                    {runningExtsExpanded ? '▾' : '▸'}
                  </span>
                </button>
                {runningExtsExpanded &&
                  activeExtensions.map((ext) => (
                    <button
                      key={ext.pluginId}
                      type="button"
                      aria-current={activeNav === `ext:${ext.pluginId}` ? 'page' : undefined}
                      class={`nav-item ${activeNav === `ext:${ext.pluginId}` ? 'active' : ''}`}
                      style={{ paddingLeft: '24px' }}
                      onClick={() => onNavigate(`ext:${ext.pluginId}`)}
                    >
                      <span>{pickExtDisplayName(ext, locale)}</span>
                      <span class="live-dot" style={{ marginLeft: 'auto' }} />
                    </button>
                  ))}
              </>
            )}
          </div>
        )}
      </div>

      <div class="aside-footer">
        <ThemeSwitcher />
        <UiModeSwitcher />
        <LocaleSwitcher />
        <button
          type="button"
          class="ghost small"
          style={{ width: '100%', justifyContent: 'center', color: 'var(--muted)' }}
          disabled={quitting}
          onClick={onQuit}
        >
          <IconPower size={13} />
          <span>{isPro ? t('admin.quitBtn') : t('admin.simpleQuitBtn')}</span>
        </button>
      </div>
    </aside>
  );
}
