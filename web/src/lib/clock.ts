export interface ClockZoneDisplay {
  time: string;
  date: string;
  invalid?: boolean;
}

export interface CountdownDisplay {
  text: string;
  past: boolean;
  invalid?: boolean;
}

export function formatClockZone(
  now: Date,
  tz: string | undefined,
  format: "12h" | "24h",
  showSeconds: boolean,
): ClockZoneDisplay {
  if (!(now instanceof Date) || Number.isNaN(now.getTime())) {
    return { time: "--:--", date: "Invalid date", invalid: true };
  }

  const trimmedTz = tz?.trim() || undefined;
  const timeOpts: Intl.DateTimeFormatOptions = {
    hour: "2-digit",
    minute: "2-digit",
    ...(showSeconds ? { second: "2-digit" } : {}),
    hourCycle: format === "12h" ? "h12" : "h23",
    ...(trimmedTz ? { timeZone: trimmedTz } : {}),
  };
  const dateOpts: Intl.DateTimeFormatOptions = {
    weekday: "short",
    month: "short",
    day: "numeric",
    ...(trimmedTz ? { timeZone: trimmedTz } : {}),
  };

  try {
    const time = new Intl.DateTimeFormat("en-US", timeOpts).format(now);
    const date = new Intl.DateTimeFormat("en-US", dateOpts).format(now);
    return { time, date };
  } catch (err) {
    if (err instanceof RangeError) {
      return { time: "--:--", date: "Invalid timezone", invalid: true };
    }
    throw err;
  }
}

export function formatCountdown(now: Date, targetIso: string): CountdownDisplay {
  if (!(now instanceof Date) || Number.isNaN(now.getTime())) {
    return { text: "Invalid date", past: false, invalid: true };
  }
  const trimmed = typeof targetIso === "string" ? targetIso.trim() : "";
  if (!trimmed) {
    return { text: "Invalid date", past: false, invalid: true };
  }

  const targetMs = Date.parse(trimmed);
  if (Number.isNaN(targetMs)) {
    return { text: "Invalid date", past: false, invalid: true };
  }

  const diffMs = targetMs - now.getTime();
  if (diffMs > 0) {
    const totalMinutes = Math.floor(diffMs / 60_000);
    if (totalMinutes < 1) {
      return { text: "< 1m", past: false };
    }
    const totalHours = Math.floor(totalMinutes / 60);
    const days = Math.floor(totalHours / 24);
    const hours = totalHours % 24;
    const mins = totalMinutes % 60;
    if (days >= 1) {
      return { text: `${days}d ${hours}h`, past: false };
    }
    return { text: `${hours}h ${mins}m`, past: false };
  }

  const pastDays = Math.floor(-diffMs / 86_400_000);
  if (pastDays >= 1) {
    return { text: `${pastDays}d ago`, past: true };
  }
  return { text: "Passed", past: true };
}
