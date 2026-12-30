// After a refused setup form, focus the first invalid field, so its error
// (aria-describedby) is announced and the user lands where to fix it.
const invalid = document.querySelector('form [aria-invalid="true"]');
if (invalid instanceof HTMLElement && !document.querySelector("[autofocus]")) invalid.focus();
