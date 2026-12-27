// A card that sits straight on the page has the same corner as the one beside it
// (docs/ui-guidelines.md, 1.4). Each used to choose its own, so a host's card and
// the panel under it were rounded differently.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';

/** The component, and the rules in it that draw an outermost card. */
const CARDS: string[][] = [
  ['lib/aicontext/AiContextCard', '.repository'],
  ['lib/aicontext/SetupWizard', '.result-panel'],
  ['lib/command/Hero', '.figure'],
  ['lib/command/HostLane', '.lane'],
  ['lib/command/HourChart', '.chart'],
  ['lib/command/RailSection', '.rail-section :global(.row)'],
  ['lib/comparisons/ComparisonReport', '.comparison-card'],
  ['lib/components/ChartPanel', '.chart-panel'],
  ['lib/components/DataGrid', '.grid'],
  ['lib/components/Disclosure', '.disclosure'],
  ['lib/components/MetricGrid', '.metric'],
  ['lib/components/Wizard', '.panel'],
  ['lib/hosts/AddHostFlow', '.panel'],
  ['lib/hosts/HostCard', '.card'],
  ['lib/insights/ProvisioningPulse', '.pulse'],
  ['lib/insights/RunnerInsights', '.how summary'],
  ['lib/installations/InstallationCard', '.card'],
  ['lib/installations/WebhookHealth', '.panel'],
  ['lib/jobs/SizeAdvice', 'summary', '.body'],
  ['lib/kennel/Finding', '.finding'],
  ['lib/kennel/KennelFixCard', '.card'],
  ['lib/kennel/KennelRail', '.rail :global(.rail-switch)'],
  ['lib/logs/LogViewer', '.viewer'],
  ['lib/mcp/CardTable', '.frame'],
  ['lib/optimisations/CachePreviewCard', '.card'],
  ['lib/optimisations/CheckoutPreviewCard', '.card'],
  ['lib/optimisations/OptimisationGate', '.gate'],
  ['lib/optimisations/PublicationGate', '.gate'],
  ['lib/optimisations/ReadinessPreviewCard', '.card'],
  ['lib/optimisations/ShardingPreviewCard', '.card'],
  ['lib/overview/FirstRun', '.firstrun'],
  ['lib/overview/OverviewDisclosure', 'details'],
  ['lib/overview/ProblemsSummary', '.summary'],
  ['lib/pools/AutoPoolsPanel', '.panel'],
  ['lib/pools/PoolActionBar', '.bar'],
  ['lib/pools/PoolCheck', '.check'],
  ['lib/pools/PoolSection', '.section'],
  ['lib/pools/PoolWarnings', '.warnings:not(.bare)'],
  ['lib/providers/MachineBand', '.band'],
  ['lib/providers/PoolsTab', '.pools'],
  ['lib/providers/ProviderCard', '.card'],
  ['lib/repairs/AttemptFacts', '.card'],
  ['lib/repairs/AutomaticCard', '.card'],
  ['lib/repairs/CaseCard', '.case'],
  ['lib/repairs/DecisionCard', '.next'],
  ['lib/repairs/NoticeCard', '.notice'],
  ['lib/repairs/PullRequestBar', '.bar'],
  ['lib/repairs/RepairSetupPanel', '.card'],
  ['lib/repairs/SetupBar', '.bar'],
  ['lib/repairs/TechnicalDetails', '.tech'],
  ['lib/settings/AboutPanel', '.panel'],
  ['lib/settings/AccountPanel', '.profile', '.card'],
  ['lib/settings/AppearancePanel', '.settings'],
  ['lib/settings/AssistantEliCard', '.eli'],
  ['lib/settings/AssistantPanel', '.switches'],
  ['lib/settings/AssistantProviderCard', '.card'],
  ['lib/settings/AssistantStyleCard', '.style'],
  ['lib/settings/BackupsPanel', '.panel'],
  ['lib/settings/ConfigurationPanel', '.panel', '.controls', '.notes', '.group'],
  ['lib/settings/EventsPanel', '.settings'],
  ['lib/settings/McpClientsPanel', '.panel'],
  ['lib/settings/McpConnectionsPanel', '.panel'],
  ['lib/settings/RepairsCard', '.card'],
  ['lib/settings/SettingsIndex', '.profile', 'ul'],
  ['lib/settings/SettingsRail', '.rail'],
  ['lib/settings/TokensPanel', '.panel'],
  ['lib/settings/TransferPanel', '.transfer'],
  ['lib/settings/UsersPanel', '.panel'],
  ['lib/twostep/TwoStepPanel', '.card'],
  ['lib/usage/ReleaseTable', '.frame'],
  ['routes/AiContext', '.context-summary', '.context-benefits'],
  ['routes/CachePreview', '.card'],
  ['routes/CheckoutPreview', '.card'],
  ['routes/CommandCentre', '.lane-skeleton'],
  ['routes/Comparisons', '.comparison-card'],
  ['routes/EliRepairAttempt', '.timeline-fold > summary'],
  ['routes/EliRepairs', '.clear'],
  ['routes/Hosts', '.card-skeleton', '.panel'],
  ['routes/Installations', '.card-skeleton'],
  ['routes/Jobs', '.fleet-context > summary', '.activity-history summary'],
  ['routes/Kennel', '.tile-skeleton'],
  ['routes/KennelFixTimeout', '.card'],
  ['routes/KennelRepository', '.waived'],
  ['routes/PoolDetail', '.panel'],
  ['routes/Pools', '.demand summary'],
  ['routes/ProviderDetail', '.frame'],
  ['routes/Providers', '.card-skeleton', '.panel'],
  ['routes/Queue', '.policy'],
  ['routes/ReadinessPreview', '.card'],
  ['routes/RunnerDetail', '.unavailable'],
  ['routes/Runners', '.fold summary'],
  ['routes/ShardingPreview', '.card'],
  ['routes/Usage', '.frame'],
  ['status/StatusPage', '.state', '.facts div', '.reason'],
];

for (const [file, ...selectors] of CARDS) {
  test(`${file} draws the page's card corner`, () => {
    const source = readFileSync(new URL(`../src/${file}.svelte`, import.meta.url), 'utf8');
    const style = source
      .slice(source.indexOf('>', source.lastIndexOf('<style')) + 1)
      .replace(/\/\*[^]*?\*\//g, '');
    const rules = [...style.matchAll(/([^{}]+)\{([^{}]*)\}/g)].map((m) => ({
      selector: m[1]!.trim().replace(/\s+/g, ' '),
      radius: /border-radius: ([^;]+);/.exec(m[2]!)?.[1],
    }));
    for (const selector of selectors) {
      const drawn = rules.find((rule) => rule.selector === selector && rule.radius);
      assert.equal(drawn?.radius, 'var(--z-radius-xl)', selector);
    }
  });
}
