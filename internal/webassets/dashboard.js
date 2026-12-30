(() => {
  const overview = document.getElementById("dashboard-overview");
  const status = document.getElementById("activity-status");
  if (!overview || !status) return;
  status.hidden = false;
  let pending = false;
  const refresh = async () => {
    if (document.hidden || pending) return;
    pending = true;
    const controller = new AbortController();
    const timeout = setTimeout(() => controller.abort(), 5000);
    try {
      const response = await fetch(overview.dataset.refresh || "/dashboard/activity", {
        credentials: "same-origin", cache: "no-store", signal: controller.signal
      });
      if (response.status === 401) {
        window.location.assign("/login");
        return;
      }
      if (!response.ok || !response.headers.get("Content-Type")?.startsWith("text/html")) throw new Error("unavailable");
      const html = await response.text();
      const version = response.headers.get("X-Campaign-Version");
      if (version) document.querySelectorAll('input[name="version"]').forEach(input => { input.value = version; });
      const campaignStatus = response.headers.get("X-Campaign-Status");
      if (campaignStatus && overview.dataset.campaignStatus !== campaignStatus) { window.location.reload(); return; }
      const csrf = response.headers.get("X-CSRF-Token");
      if (csrf) document.querySelectorAll('input[name="csrf"]').forEach(input => { input.value = csrf; });
      if (overview.innerHTML.trim() !== html.trim()) {
        const focused = overview.contains(document.activeElement) ? document.activeElement.getAttribute("href") : null;
        const fragment = new DOMParser().parseFromString(html, "text/html");
        overview.replaceChildren(...fragment.body.childNodes);
        if (focused) Array.from(overview.querySelectorAll("a")).find(link => link.getAttribute("href") === focused)?.focus({preventScroll: true});
      }
      status.textContent = "Updates every 15 seconds";
    } catch {
      status.textContent = "Connection lost. Retrying…";
    } finally {
      clearTimeout(timeout);
      pending = false;
    }
  };
  setInterval(refresh, 15000);
  document.addEventListener("visibilitychange", refresh);
})();

(() => {
  const search = document.getElementById("help-search");
  if (!search) return;
  const query = document.getElementById("help-query");
  const articles = [...document.querySelectorAll(".help-topic")];
  const status = document.getElementById("help-search-status");
  const filter = () => {
    const terms = query.value.trim().toLocaleLowerCase().split(/\s+/).filter(Boolean);
    let count = 0;
    articles.forEach(article => {
      const text = article.textContent.toLocaleLowerCase();
      article.hidden = !terms.every(term => text.includes(term));
      if (!article.hidden) count++;
    });
    status.textContent = count ? `${count} topics shown` : "No matching topics. Try a shorter search or clear the filter.";
  };
  const reveal = () => {
    const topic = articles.find(article => `#${article.id}` === location.hash);
    if (topic) { query.value = ""; filter(); topic.scrollIntoView(); }
  };
  search.hidden = false;
  query.addEventListener("input", filter);
  document.getElementById("help-clear").addEventListener("click", () => { query.value = ""; filter(); query.focus(); });
  document.querySelectorAll('a[href^="#"]').forEach(link => link.addEventListener("click", () => { query.value = ""; filter(); }));
  window.addEventListener("hashchange", reveal);
  filter(); reveal();
})();
