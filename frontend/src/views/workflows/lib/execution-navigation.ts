export const withReturnContext = (href: string, returnID: string): string => {
  const url = new URL(href, "https://snapforge.invalid");

  url.searchParams.set("return", returnID);

  return `${url.pathname}${url.search}${url.hash}`;
};
