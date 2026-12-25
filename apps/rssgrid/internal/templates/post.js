// Inside the dashboard's dialog, closing hands control back to the
// dashboard. Opened on its own, Close is a link to the dashboard.
if (window.parent !== window) {
    const close = () => window.parent.postMessage({ type: 'closeDialog' }, location.origin);
    document.getElementById('closePost').addEventListener('click', (e) => {
        e.preventDefault();
        close();
    });
    document.addEventListener('keydown', (e) => {
        if (e.key === 'Escape') {
            close();
        }
    });
}
