// Fills in the latest release tag and the download count from the GitHub API.
// Kept out of index.html so the CSP can be script-src 'self' rather than
// 'unsafe-inline'.  The tag is API data: it is checked against vX.Y.Z and only
// ever written through textContent and text nodes, never innerHTML.
fetch('https://api.github.com/repos/michaelsanford/wtop/releases')
  .then(r => r.json())
  .then(releases => {
    if (!Array.isArray(releases) || releases.length === 0) return;
    const latest = releases[0];
    const v = latest && latest.tag_name;
    if (typeof v === 'string' && /^v\d+\.\d+\.\d+$/.test(v)) {
      document.getElementById('latest-version').textContent = v;
      document.getElementById('dl-btn').href =
        'https://github.com/michaelsanford/wtop/releases/tag/' + encodeURIComponent(v);
      document.querySelectorAll('pre').forEach(pre => {
        const walker = document.createTreeWalker(pre, NodeFilter.SHOW_TEXT);
        for (let n = walker.nextNode(); n; n = walker.nextNode()) {
          if (n.nodeValue.includes('v1.0.0')) n.nodeValue = n.nodeValue.replaceAll('v1.0.0', v);
        }
      });
    }
    let total = 0;
    releases.forEach(rel => {
      (rel.assets || []).forEach(asset => {
        if (asset.name && asset.name.endsWith('.exe')) total += asset.download_count || 0;
      });
    });
    if (total > 0) {
      const dlElem = document.getElementById('download-count');
      if (dlElem) dlElem.textContent = total.toLocaleString() + ' downloads';
    }
  })
  .catch(() => {});