<script lang="ts">
  import { onMount } from 'svelte';
  import {
    BottomNav,
    LandscapeMark,
    ScrollToTop,
    SiteHeader,
    StatusPill,
    ThemeToggle,
    Toast,
    type NavItem,
  } from '@frc2064/ui';
  import { createTheme } from '@frc2064/ui/theme';
  import {
    BarChart3,
    ClipboardCheck,
    FileText,
    Film,
    LayoutDashboard,
    ScanBarcode,
    Settings,
    Tv,
  } from 'lucide-svelte';
  import PitScannerModal from './components/PitScannerModal.svelte';
  import { appStore } from './lib/store.svelte';
  import OverviewView from './views/OverviewView.svelte';
  import PitOpsView from './views/PitOpsView.svelte';
  import PitDisplayView from './views/PitDisplayView.svelte';
  import ScoutingView from './views/ScoutingView.svelte';
  import ScoutView from './views/ScoutView.svelte';
  import FootageView from './views/FootageView.svelte';
  import LogsView from './views/LogsView.svelte';
  import SettingsView from './views/SettingsView.svelte';

  const theme = createTheme({ key: 'bromeliad_theme_v1' });

  let pathname = $state(typeof window !== 'undefined' ? window.location.pathname : '/');
  let scannerOpen = $state(false);

  function navigate(path: string) {
    if (path === pathname) return;
    window.history.pushState({}, '', path);
    pathname = path;
    window.scrollTo({ top: 0, behavior: 'smooth' });
  }

  function handleInterceptNav(e: MouseEvent) {
    if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) {
      return;
    }
    const target = e.target as HTMLElement | null;
    const anchor = target?.closest('a[href]') as HTMLAnchorElement | null;
    if (!anchor) return;
    const href = anchor.getAttribute('href');
    if (!href || !href.startsWith('/') || href.startsWith('/api/')) return;
    e.preventDefault();
    navigate(href);
  }

  onMount(() => {
    void appStore.init();
    const onPop = () => {
      pathname = window.location.pathname;
    };
    window.addEventListener('popstate', onPop);
    window.addEventListener('click', handleInterceptNav);
    return () => {
      window.removeEventListener('popstate', onPop);
      window.removeEventListener('click', handleInterceptNav);
      appStore.disconnectSSE();
    };
  });

  const navItems = $derived<NavItem[]>(
    appStore.standalonePWA
      ? [{ href: '/scout', label: 'Stand scout', icon: BarChart3 }]
      : [
          { href: '/', label: appStore.isPitMode ? 'Dashboard' : 'Overview', icon: LayoutDashboard },
          ...(appStore.isPitMode
            ? [
                {
                  href: '/pit',
                  label: 'Pit ops',
                  icon: ClipboardCheck,
                  badge:
                    appStore.highPriorityOpenIssues.length > 0
                      ? appStore.highPriorityOpenIssues.length
                      : undefined,
                },
                {
                  href: '/scouting',
                  label: 'Scouting',
                  icon: BarChart3,
                },
              ]
            : []),
          {
            href: '/footage',
            label: 'Footage',
            icon: Film,
            badge:
              appStore.isPitMode && appStore.unsyncedSessions.length > 0
                ? appStore.unsyncedSessions.length
                : undefined,
          },
          {
            href: '/logs',
            label: 'Robot logs',
            icon: FileText,
            badge:
              appStore.isPitMode && appStore.unsyncedRoboRIOLogs.length > 0
                ? appStore.unsyncedRoboRIOLogs.length
                : undefined,
          },
          { href: '/settings', label: 'Settings', icon: Settings },
        ],
  );

  const headerPill = $derived.by(() => {
    if (appStore.standalonePWA) {
      return { label: 'pit.2064.team', tone: 'teal' as const };
    }
    if (appStore.isPitMode && appStore.isOurMatchQueuing && appStore.eventData?.next_match) {
      return {
        label: `${appStore.eventData.next_match.short_label} · ${appStore.eventData.next_match.queue_status}`,
        tone: 'warning' as const,
      };
    }
    if (!appStore.coprocessorReachable) {
      return { label: appStore.isPitMode ? 'Pit PC' : 'Robot offline', tone: 'neutral' as const };
    }
    if (appStore.service?.recording) {
      return { label: 'Recording', tone: 'success' as const };
    }
    if (appStore.activeJobs.length > 0) {
      return { label: `Syncing (${appStore.activeJobs.length})`, tone: 'info' as const };
    }
    return { label: appStore.isPitMode ? 'Robot linked' : 'Standby', tone: 'success' as const };
  });
</script>

{#if pathname === '/display' && appStore.isPitMode}
  <PitDisplayView onexit={() => navigate('/')} />
  <Toast />
{:else}
  <div class="app-shell">
    <SiteHeader items={navItems} pathname={appStore.standalonePWA ? '/scout' : pathname}>
      {#snippet brand()}
        <a
          href={appStore.standalonePWA ? '/scout' : '/'}
          class="flex items-center gap-2 no-underline sm:gap-2.5"
          style="color: var(--color-on-surface)"
        >
          <LandscapeMark variant="bromeliad" size={32} />
          <span class="brand-mark type-num max-sm:hidden">2064</span>
          <span class="type-title">
            {appStore.standalonePWA ? 'Pit Scout' : 'Bromeliad'}
          </span>
        </a>
      {/snippet}

      {#snippet actions()}
        {#if appStore.isPitMode}
          <button
            type="button"
            class="btn btn-tonal hidden md:inline-flex"
            onclick={() => (scannerOpen = true)}
            title="Scan scout or pit fix QR code (USB barcode scanner or webcam)"
          >
            <ScanBarcode size={15} />
            <span>Scan QR</span>
          </button>
          <button
            type="button"
            class="btn btn-secondary hidden sm:inline-flex"
            onclick={() => navigate('/display')}
            title="Open full-screen Pit TV wallboard"
          >
            <Tv size={15} />
            <span>Pit TV</span>
          </button>
        {/if}
        <StatusPill tone={headerPill.tone} size="sm">{headerPill.label}</StatusPill>
        <ThemeToggle {theme} />
      {/snippet}
    </SiteHeader>

    <main class="max-w-7xl mx-auto px-4 sm:px-6 py-6 sm:py-8">
      {#if appStore.standalonePWA || pathname === '/scout'}
        <ScoutView />
      {:else if pathname === '/pit' && appStore.isPitMode}
        <PitOpsView onopenscanner={() => (scannerOpen = true)} />
      {:else if pathname === '/scouting' && appStore.isPitMode}
        <ScoutingView onopenscanner={() => (scannerOpen = true)} onnavigate={navigate} />
      {:else if pathname === '/footage'}
        <FootageView />
      {:else if pathname === '/logs'}
        <LogsView />
      {:else if pathname === '/settings'}
        <SettingsView {theme} />
      {:else}
        <OverviewView onnavigate={navigate} />
      {/if}
    </main>

    {#if !appStore.standalonePWA}
      <BottomNav items={navItems} {pathname} />
    {/if}
    <ScrollToTop />
    <Toast />
  </div>

  {#if appStore.isPitMode}
    <PitScannerModal bind:open={scannerOpen} onclose={() => (scannerOpen = false)} />
  {/if}
{/if}
