<script lang="ts">
  import { tileHealth } from "../lib/health.svelte";

  interface Props {
    boardSlug: string;
    /** ids the viewer may open in the editor */
    fixableIds?: Set<string>;
    onFix?: (itemID: string) => void;
  }

  let { boardSlug, fixableIds, onFix }: Props = $props();
  let expanded = $state(false);

  const RANK = { bad: 0, warn: 1, ok: 2, pending: 3 } as const;
  const tiles = $derived(
    Object.values(tileHealth)
      .filter((t) => t.board === boardSlug)
      .sort((a, b) => RANK[a.state] - RANK[b.state])
  );
  const alerts = $derived(
    tiles.flatMap((t) => t.problems.map((p) => ({ ...p, id: t.id }))).sort((a, b) => RANK[a.state] - RANK[b.state])
  );
  const pending = $derived(tiles.filter((t) => t.state === "pending").length);
  // Phones get two, so the tiles stay on the first screen.
  const limit = window.matchMedia("(max-width: 639px)").matches ? 2 : 4;
  const shown = $derived(expanded ? alerts : alerts.slice(0, limit));

  function showTile(id: string) {
    const el = document.querySelector<HTMLElement>(`[data-tile="${CSS.escape(id)}"]`);
    el?.scrollIntoView({ behavior: "smooth", block: "center" });
    el?.focus({ preventScroll: true });
  }
</script>

{#if tiles.length > 0}
  <section class="card watch" aria-label="Service status">
    <div aria-live="polite">
      <h2>
        {#if alerts.length > 0}
          {alerts.length === 1 ? "1 thing needs attention" : `${alerts.length} things need attention`}
        {:else if pending > 0}
          Checking services…
        {:else}
          Everything is up
        {/if}
      </h2>
      <p>{tiles.length} watched{pending > 0 && alerts.length > 0 ? ` · ${pending} still checking` : ""}</p>
    </div>
    <div class="lamps" aria-hidden="true">
      {#each tiles.slice(0, 60) as t (t.id)}
        <span class={t.state}></span>
      {/each}
    </div>
    {#if alerts.length > 0}
      <ul class="alerts">
        {#each shown as a}
          <li class="alert" class:warn={a.state === "warn"}>
            <span class="dot"></span>
            <strong>{a.title}</strong>
            <span class="hint">{a.hint}</span>
            <span class="acts">
              <button type="button" class="btn btn-ghost" onclick={() => showTile(a.id)}>Show</button>
              {#if a.fixable && onFix && fixableIds?.has(a.id)}
                <button type="button" class="btn btn-secondary" onclick={() => onFix(a.id)}>Fix</button>
              {/if}
            </span>
          </li>
        {/each}
      </ul>
      {#if alerts.length > limit}
        <button type="button" class="btn btn-ghost more" onclick={() => (expanded = !expanded)}>
          {expanded ? "Show fewer" : `Show ${alerts.length - limit} more`}
        </button>
      {/if}
    {/if}
  </section>
{/if}

<style>
  .watch {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px 16px;
    padding: 14px 16px;
  }
  h2 {
    margin: 0;
    font-size: 18px;
    font-weight: 600;
    letter-spacing: -0.01em;
  }
  p {
    margin: 0;
    font-size: 12px;
    color: var(--haze);
  }
  .lamps {
    display: flex;
    flex-wrap: wrap;
    gap: 3px;
    margin-left: auto;
  }
  .lamps span {
    width: 6px;
    height: 22px;
    border-radius: 2px;
    background: var(--rope-stronger);
  }
  .lamps .ok {
    background: color-mix(in srgb, var(--afloat) 55%, transparent);
  }
  .lamps .warn {
    background: var(--signal);
  }
  .lamps .bad {
    background: var(--adrift);
  }
  .alerts {
    flex-basis: 100%;
    margin: 0;
    padding: 0;
    list-style: none;
    display: grid;
    gap: 6px;
  }
  .alert {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 4px 10px;
    padding: 6px 6px 6px 12px;
    border-radius: var(--radius-btn);
    background: var(--adrift-wash);
  }
  .alert.warn {
    background: color-mix(in srgb, var(--signal) 12%, transparent);
  }
  .alert strong {
    font-weight: 500;
  }
  .dot {
    width: 8px;
    height: 8px;
    border-radius: 999px;
    background: var(--adrift);
    flex-shrink: 0;
  }
  .warn .dot {
    background: var(--signal);
  }
  .hint {
    font-size: 13px;
    color: var(--mist);
  }
  .acts {
    display: flex;
    gap: 6px;
    margin-left: auto;
  }
  .more {
    flex-basis: 100%;
  }
  @media (max-width: 639px) {
    .lamps {
      margin-left: 0;
      flex-basis: 100%;
    }
    /* the tile itself repeats the hint */
    .hint {
      display: none;
    }
  }
</style>
