// Conversation drafts, task outputs and the editor share the console document surface.
export function documentPreviewArticle() {
  const article = document.createElement('article');
  article.className = 'chat-document-preview';
  article.dataset.mdRender = '1';
  return article;
}

// html is produced by the Markdown or object renderer. Contain each wide table
// independently so reading it never scrolls the dialog title or the controls.
export function setDocumentPreview(article, html, title = '') {
  article.innerHTML = html;
  const heading = article.querySelector(':scope > h1:first-child');
  if (title && heading?.textContent.trim() === title.trim()) heading.remove();
  for (const table of article.querySelectorAll('table')) {
    if (table.closest('.table-responsive')) continue;
    const scroller = article.ownerDocument.createElement('div');
    scroller.className = 'table-responsive';
    table.replaceWith(scroller);
    scroller.append(table);
  }
}
