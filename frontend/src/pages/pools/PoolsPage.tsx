// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

import { useTranslation } from 'react-i18next';
import { ConfigProvider, Layout, Tabs, Typography } from 'antd';

import { useTheme } from '@/hooks/useTheme';
import AppSidebar from '@/layouts/AppSidebar';

import LiveTab from './LiveTab';
import RulesTab from './RulesTab';
import { LanesTab, PoolsTab, ProfilesTab, TunnelsTab } from './tabs';

export default function PoolsPage() {
  const { t } = useTranslation();
  const { isDark, isUltra, antdThemeConfig } = useTheme();
  const pageClass = `pools-page ${isDark ? 'is-dark' : ''} ${isUltra ? 'is-ultra' : ''}`.trim();

  return (
    <ConfigProvider theme={antdThemeConfig}>
      <Layout className={pageClass}>
        <AppSidebar />
        <Layout className="content-shell">
          <Layout.Content className="content-area">
            <div data-testid="pools-page">
              <Typography.Title level={4}>{t('pages.pools.title')}</Typography.Title>
              <Typography.Paragraph type="secondary">
                {t('pages.pools.subtitle')}
              </Typography.Paragraph>
              <Typography.Paragraph>{t('pages.pools.guide')}</Typography.Paragraph>
              <Tabs
                items={[
                  {
                    key: 'tunnels',
                    label: t('pages.pools.tabs.tunnels'),
                    children: <TunnelsTab />,
                  },
                  {
                    key: 'pools',
                    label: t('pages.pools.tabs.pools'),
                    children: <PoolsTab />,
                  },
                  {
                    key: 'lanes',
                    label: t('pages.pools.tabs.lanes'),
                    children: <LanesTab />,
                  },
                  {
                    key: 'profiles',
                    label: t('pages.pools.tabs.profiles'),
                    children: <ProfilesTab />,
                  },
                  {
                    key: 'rules',
                    label: t('pages.pools.tabs.rules'),
                    children: <RulesTab />,
                  },
                  {
                    key: 'live',
                    label: t('pages.pools.tabs.live'),
                    // A hidden tab must stop polling: the server captures while it is polled.
                    destroyOnHidden: true,
                    children: <LiveTab />,
                  },
                ]}
              />
            </div>
          </Layout.Content>
        </Layout>
      </Layout>
    </ConfigProvider>
  );
}
