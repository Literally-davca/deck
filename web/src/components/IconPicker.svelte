<script lang="ts">
  import { dismiss } from "../lib/dismiss";
  import { onMount } from "svelte";
  import { api, ICON_ACCEPT, uploadIcon, type CustomIconInfo } from "../lib/api";
  import {
    COLOR_SWATCHES,
    COMMON_EMOJIS,
    CURATED_DASHBOARD_ICONS,
    CURATED_MDI_ICONS,
  } from "../lib/templates";

  interface Props {
    value: string;
    iconColor?: string;
    onChange: (icon: string, iconColor: string) => void;
  }

  let { value, iconColor = "", onChange }: Props = $props();

  let open = $state(false);
  let tab = $state<"uploads" | "dashboard" | "mdi" | "emoji">("dashboard");
  let query = $state("");
  let customIcons = $state<CustomIconInfo[]>([]);
  let uploading = $state(false);
  let uploadErr = $state("");
  let uploadNote = $state("");
  let dragOver = $state(false);

  async function loadUploadedIcons() {
    try {
      const res = await api<{ icons: CustomIconInfo[] }>("/api/admin/icons");
      customIcons = res.icons || [];
    } catch {
      customIcons = [];
    }
  }

  async function uploadFile(file: File | null | undefined) {
    if (!file) return;
    uploadErr = "";
    uploadNote = "";
    uploading = true;
    try {
      const created = await uploadIcon(file);
      await loadUploadedIcons();
      // a pack stays open so one of its icons can be picked
      if (created.count > 1 || created.skipped?.length) {
        uploadNote = created.summary;
      } else {
        onChange(created.name, iconColor);
        open = false;
      }
    } catch (e) {
      uploadErr = e instanceof Error ? e.message : "Icon upload failed";
    } finally {
      uploading = false;
    }
  }

  function onDrop(ev: DragEvent) {
    ev.preventDefault();
    dragOver = false;
    uploadFile(ev.dataTransfer?.files?.[0]);
  }

  onMount(() => {
    loadUploadedIcons();
  });

  const filteredDashboard = $derived(
    CURATED_DASHBOARD_ICONS.filter((ic) => !query.trim() || ic.includes(query.trim().toLowerCase()))
  );
  const filteredMDI = $derived(
    CURATED_MDI_ICONS.filter((ic) => !query.trim() || ic.toLowerCase().includes(query.trim().toLowerCase()))
  );
  const filteredUploads = $derived(
    customIcons.filter((ic) => !query.trim() || ic.name.toLowerCase().includes(query.trim().toLowerCase()))
  );
</script>

<div class="ip-wrap">
  <div class="ip-row">
    <div
      class="ip-preview"
      style={iconColor ? `background: color-mix(in srgb, ${iconColor} 18%, var(--pier-raised)); border-color: color-mix(in srgb, ${iconColor} 40%, transparent);` : ""}
    >
      {#if value?.startsWith("emoji:")}
        <span class="ip-emoji">{value.slice(6)}</span>
      {:else if value?.startsWith("mdi:") && iconColor}
        <span
          class="ip-mask"
          style={`background-color:${iconColor}; -webkit-mask-image:url(/api/icons/${encodeURIComponent(value)}); mask-image:url(/api/icons/${encodeURIComponent(value)});`}
        ></span>
      {:else if value}
        <img src={`/api/icons/${encodeURIComponent(value)}`} alt="" width="24" height="24" />
      {:else}
        <span class="ip-empty">DK</span>
      {/if}
    </div>
    <input
      class="input mono"
      value={value}
      placeholder="e.g. pi-hole, mdi:lightbulb, emoji:💡"
      oninput={(e) => onChange((e.currentTarget as HTMLInputElement).value, iconColor)}
    />
    <button type="button" class="btn btn-secondary" onclick={() => { open = !open; if (open) loadUploadedIcons(); }}>
      {open ? "Close" : "Choose..."}
    </button>
  </div>

  {#if open}
    <span hidden use:dismiss={{ close: () => (open = false), escOnly: true }}></span>
    <div class="card ip-drawer">
      <div class="ip-tabs">
        <button type="button" class="btn btn-ghost" class:active={tab === "uploads"} onclick={() => (tab = "uploads")}>My Uploads ({customIcons.length})</button>
        <button type="button" class="btn btn-ghost" class:active={tab === "dashboard"} onclick={() => (tab = "dashboard")}>Homelab Logos</button>
        <button type="button" class="btn btn-ghost" class:active={tab === "mdi"} onclick={() => (tab = "mdi")}>HA MDI</button>
        <button type="button" class="btn btn-ghost" class:active={tab === "emoji"} onclick={() => (tab = "emoji")}>Emoji</button>
      </div>

      <div class="ip-color-bar">
        <span class="ip-lbl">Icon color</span>
        <div class="swatches">
          <button
            type="button"
            class="swatch-none"
            class:selected={!iconColor}
            title="Default color"
            onclick={() => onChange(value, "")}
          >×</button>
          {#each COLOR_SWATCHES as sw}
            <button
              type="button"
              class="swatch"
              class:selected={iconColor.toLowerCase() === sw.toLowerCase()}
              style={`background:${sw}`}
              aria-label={`Color ${sw}`}
              onclick={() => onChange(value, sw)}
            ></button>
          {/each}
          <input
            class="input mono color-hex"
            placeholder="#2CC5C0"
            value={iconColor}
            oninput={(e) => onChange(value, (e.currentTarget as HTMLInputElement).value)}
          />
        </div>
      </div>

      {#if tab !== "emoji"}
        <input class="input" bind:value={query} placeholder="Filter icons..." />
      {/if}

      {#if tab === "uploads"}
        <label
          class="drop-zone"
          class:drag={dragOver}
          ondragover={(e) => { e.preventDefault(); dragOver = true; }}
          ondragleave={() => (dragOver = false)}
          ondrop={onDrop}
        >
          <input
            type="file"
            accept={ICON_ACCEPT}
            style="display:none"
            onchange={(e) => uploadFile((e.currentTarget as HTMLInputElement).files?.[0])}
          />
          <span>{uploading ? "Uploading icon..." : "Drop an image (SVG, PNG, JPG, GIF, WebP, AVIF, BMP, ICO; max 512 KB) or a .svgz, .gz or .zip (max 5 MB), or click"}</span>
        </label>
        {#if uploadErr}<div class="ip-err">{uploadErr}</div>{/if}
        {#if uploadNote}<div class="ip-hint" role="status">{uploadNote}</div>{/if}
        <div class="ip-grid">
          {#each filteredUploads as ic}
            <button
              type="button"
              class="ip-item"
              class:selected={value === ic.name}
              title={ic.name}
              onclick={() => { onChange(ic.name, iconColor); open = false; }}
            >
              <img src={ic.url} alt="" width="24" height="24" loading="lazy" />
              <span>{ic.name.replace(/^custom-/, "")}</span>
            </button>
          {/each}
        </div>
      {:else if tab === "dashboard"}
        <div class="ip-grid">
          {#each filteredDashboard as slug}
            <button
              type="button"
              class="ip-item"
              class:selected={value === slug}
              onclick={() => { onChange(slug, iconColor); open = false; }}
            >
              <img src={`/api/icons/${encodeURIComponent(slug)}`} alt="" width="24" height="24" loading="lazy" />
              <span>{slug}</span>
            </button>
          {/each}
        </div>
      {:else if tab === "mdi"}
        <div class="ip-hint">Click a common HA icon below or type any <code class="mono">mdi:&lt;name&gt;</code> slug directly above.</div>
        <div class="ip-grid">
          {#each filteredMDI as slug}
            <button
              type="button"
              class="ip-item"
              class:selected={value === slug}
              onclick={() => { onChange(slug, iconColor); open = false; }}
            >
              <img src={`/api/icons/${encodeURIComponent(slug)}`} alt="" width="22" height="22" loading="lazy" />
              <span>{slug.slice(4)}</span>
            </button>
          {/each}
        </div>
      {:else if tab === "emoji"}
        <div class="emoji-grid">
          {#each COMMON_EMOJIS as em}
            <button
              type="button"
              class="emoji-btn"
              class:selected={value === `emoji:${em}`}
              onclick={() => { onChange(`emoji:${em}`, iconColor); open = false; }}
            >{em}</button>
          {/each}
        </div>
      {/if}
    </div>
  {/if}
</div>

<style>
  .ip-wrap {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .ip-row {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .ip-preview {
    width: 36px;
    height: 36px;
    border-radius: 8px;
    background: var(--pier-raised);
    border: 1px solid var(--rope-strong);
    display: grid;
    place-items: center;
    flex-shrink: 0;
  }
  .ip-mask {
    width: 22px;
    height: 22px;
    display: block;
    -webkit-mask-repeat: no-repeat;
    mask-repeat: no-repeat;
    -webkit-mask-position: center;
    mask-position: center;
    -webkit-mask-size: contain;
    mask-size: contain;
  }
  .ip-emoji {
    font-size: 20px;
    line-height: 1;
  }
  .ip-empty {
    font-size: 11px;
    font-weight: 600;
    color: var(--haze);
  }
  .ip-drawer {
    padding: 12px;
    background: var(--well);
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .ip-tabs {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
  }
  .ip-tabs .active {
    background: var(--compass-wash);
    color: var(--compass-text);
  }
  .ip-color-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    flex-wrap: wrap;
  }
  .ip-lbl,
  .ip-hint {
    font-size: 11px;
    color: var(--haze);
  }
  .swatches {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
  }
  .swatch,
  .swatch-none {
    width: 20px;
    height: 20px;
    border-radius: 999px;
    border: 1px solid var(--rope-strong);
    cursor: pointer;
    padding: 0;
  }
  .swatch-none {
    background: var(--pier);
    color: var(--mist);
    font-size: 12px;
    line-height: 1;
  }
  .swatch.selected,
  .swatch-none.selected {
    outline: 2px solid var(--foam);
    outline-offset: 2px;
  }
  .color-hex {
    width: 86px;
    height: 26px;
    font-size: 11px;
  }
  .drop-zone {
    border: 1px dashed var(--rope-stronger);
    border-radius: 8px;
    padding: 12px;
    text-align: center;
    font-size: 12px;
    color: var(--mist);
    cursor: pointer;
    background: var(--pier);
  }
  .drop-zone.drag {
    border-color: var(--compass);
    background: var(--compass-wash);
  }
  .ip-err {
    font-size: 12px;
    color: var(--adrift-text);
  }
  .ip-grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(84px, 1fr));
    gap: 6px;
    max-height: 185px;
    overflow: auto;
  }
  .ip-item {
    border: 1px solid var(--rope);
    background: var(--pier);
    border-radius: 8px;
    padding: 7px 4px;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 4px;
    cursor: pointer;
    color: var(--mist);
  }
  .ip-item span {
    font-size: 10px;
    max-width: 100%;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .ip-item:hover,
  .ip-item.selected {
    border-color: var(--compass);
    background: var(--compass-wash);
    color: var(--foam);
  }
  .emoji-grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(38px, 1fr));
    gap: 6px;
  }
  .emoji-btn {
    border: 1px solid var(--rope);
    background: var(--pier);
    border-radius: 8px;
    height: 36px;
    font-size: 18px;
    cursor: pointer;
  }
  .emoji-btn.selected {
    border-color: var(--compass);
    background: var(--compass-wash);
  }
  @media (pointer: coarse), (max-width: 639px) {
    .swatch,
    .swatch-none,
    .ip-wrap :global(.btn),
    .ip-wrap :global(.input),
    .ip-wrap button {
      min-width: 36px;
      min-height: 36px;
    }
  }
</style>
