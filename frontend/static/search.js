// The search box on the front page. It lives in a file instead of an inline <script> or
// onclick attribute because the Content-Security-Policy that nginx sends allows scripts from
// our own files only (see nginx.conf). The simulator's browser users click #search-button.
document.addEventListener('DOMContentLoaded', () => {
  const searchInput = document.getElementById('search-input');
  const searchButton = document.getElementById('search-button');

  function makeSearchRequest() {
    const url = new URL(window.location.href);
    url.searchParams.set('q', searchInput.value);
    window.location.href = url.toString();
  }

  searchInput.focus();
  searchButton.addEventListener('click', makeSearchRequest);
  // Search when the user presses Enter
  searchInput.addEventListener('keypress', (event) => {
    if (event.key === 'Enter') {
      makeSearchRequest();
    }
  });
});
