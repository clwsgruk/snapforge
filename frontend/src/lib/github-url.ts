export const githubURL = (value: string | undefined): string | undefined => {
  if (!value) return undefined;

  try {
    const url = new URL(value);

    const github = url.protocol === "https:" && url.host === "github.com";

    if (!github || url.username || url.password) return undefined;

    const query = new URLSearchParams();

    for (const [key, parameter] of url.searchParams) {
      if (key === "pr" && /^[0-9]{1,10}$/.test(parameter)) query.append(key, parameter);

      if (key === "check_suite_focus" && parameter === "true") query.append(key, parameter);
    }

    url.search = query.toString();

    return url.href;
  } catch {
    return undefined;
  }
};
