<script lang="ts">
  interface Repo { name: string; url: string; kinds?: string[]; release?: string; release_url?: string }
  interface Commit { repo: string; sha: string; message: string; date: string; url: string }

  let { data }: { data: Record<string, any> } = $props();

  const repos = $derived(new Map(((data.repos || []) as Repo[]).map((r) => [r.name, r])));
  const commits = $derived((data.commits || []) as Commit[]);
  const failed = $derived((data.failed || []) as string[]);

  const LABELS: Record<string, string> = { go: "Go", node: "Node", rust: "Rust", python: "Python" };

  // Links come from the server; refuse anything that is not a GitHub page.
  const gh = (url: string | undefined) => (url?.startsWith("https://github.com/") ? url : undefined);

  function when(raw: string): string {
    const d = new Date(raw);
    if (Number.isNaN(d.getTime())) return "";
    return d.toLocaleString(undefined, {
      day: "numeric",
      month: "short",
      year: d.getFullYear() === new Date().getFullYear() ? undefined : "numeric",
      hour: "2-digit",
      minute: "2-digit",
    });
  }
</script>

<ul class="commits">
  {#each commits as c (c.url)}
    {@const repo = repos.get(c.repo)}
    <li>
      <div class="line">
        <span class="msg" title={c.message}>{c.message}</span>
        <time class="date" datetime={c.date}>{when(c.date)}</time>
      </div>
      <div class="line meta">
        <a class="repo" href={gh(repo?.url)} target="_blank" rel="noopener noreferrer" title={c.repo}>{c.repo.split("/")[1]}</a>
        <a class="mono" href={gh(c.url)} target="_blank" rel="noopener noreferrer" title="See what changed">{c.sha}</a>
        {#each repo?.kinds || [] as kind}
          {#if kind === "container"}
            <span class="kind" role="img" aria-label="Has a container" title="Has a container (Dockerfile or Compose)">
              <svg viewBox="0 0 16 16" aria-hidden="true"><path d="M8 1.5 14 4.7v6.6L8 14.5 2 11.3V4.7zM2 4.7 8 8l6-3.3M8 8v6.5" /></svg>
            </span>
          {:else if kind === "helm"}
            <span class="kind" role="img" aria-label="Has a Helm chart" title="Has a Helm chart">
              <svg viewBox="0 0 16 16" aria-hidden="true"><circle cx="8" cy="8" r="4" /><path d="M8 1v3M8 12v3M1 8h3M12 8h3M3 3l2.2 2.2M10.8 10.8 13 13M13 3l-2.2 2.2M5.2 10.8 3 13" /></svg>
            </span>
          {:else if LABELS[kind]}
            <span class="lang">{LABELS[kind]}</span>
          {/if}
        {/each}
        {#if repo?.release}
          <a class="release mono" href={gh(repo.release_url)} target="_blank" rel="noopener noreferrer" title="Latest release">
            <svg viewBox="0 0 16 16" aria-hidden="true"><path d="M2 2h5.5L14 8.5 8.5 14 2 7.5zM5 5h.01" /></svg>{repo.release}
          </a>
        {/if}
      </div>
    </li>
  {:else}
    <li class="meta">No commits yet</li>
  {/each}
  {#each failed as f}
    <li class="failed">Couldn't load {f}</li>
  {/each}
</ul>

<style>
  .commits {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 8px;
    min-height: 0;
    flex: 1;
    overflow-y: auto;
    font-size: 12px;
    color: var(--mist);
  }
  .line {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }
  .msg {
    flex: 1;
    min-width: 0;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .date,
  .meta {
    font-size: 11px;
    color: var(--haze);
  }
  .date {
    white-space: nowrap;
  }
  a {
    color: inherit;
    text-decoration: none;
  }
  a:hover,
  a:focus-visible {
    color: var(--compass-text);
    text-decoration: underline;
  }
  .repo {
    color: var(--mist);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .kind,
  .release {
    display: inline-flex;
    align-items: center;
    gap: 3px;
    white-space: nowrap;
  }
  svg {
    width: 12px;
    height: 12px;
    flex: none;
    fill: none;
    stroke: currentColor;
    stroke-width: 1.4;
    stroke-linecap: round;
    stroke-linejoin: round;
  }
  .failed {
    color: var(--adrift-text);
  }
  @media (pointer: coarse), (max-width: 639px) {
    a {
      display: inline-flex;
      align-items: center;
      min-height: 36px;
      min-width: 36px;
    }
  }
</style>
