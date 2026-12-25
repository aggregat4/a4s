// Progressive enhancement: post titles are links to the post page.
// A plain left click opens the post in the dialog instead; modified
// and middle clicks keep the browser's default (new tab or window).
const dialog = document.getElementById('postDialog');
const frame = document.getElementById('postIframe');
let openedLink = null;

document.addEventListener('click', (e) => {
    const link = e.target.closest('.post-link');
    if (!link || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) {
        return;
    }
    e.preventDefault();
    openedLink = link;
    frame.src = link.href;
    dialog.showModal();
});

dialog.addEventListener('close', () => {
    // The server marked the post read when it was opened.
    openedLink?.classList.add('seen');
    openedLink = null;
    frame.src = 'about:blank';
});

// Clicking the backdrop closes the dialog.
dialog.addEventListener('click', (e) => {
    if (e.target === dialog) {
        dialog.close();
    }
});

// The post page asks to be closed (Close button or Escape).
window.addEventListener('message', (e) => {
    if (e.origin === location.origin && e.data?.type === 'closeDialog') {
        dialog.close();
    }
});
