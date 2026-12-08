// Shows that a slow request is in progress and prevents a second submit.
document.querySelectorAll("form[data-busy]").forEach((form) => {
  form.addEventListener("submit", (event) => {
    const button = event.submitter;
    if (!button || !button.dataset.busyLabel) return;
    // The clicked button's value is dropped once it is disabled, so carry it over.
    const carried = document.createElement("input");
    carried.type = "hidden";
    carried.name = button.name;
    carried.value = button.value;
    form.append(carried);
    button.textContent = button.dataset.busyLabel;
    form.querySelectorAll("button").forEach((b) => (b.disabled = true));
    form.querySelectorAll("[data-busy-hide]").forEach((el) => (el.hidden = true));
    form.querySelectorAll("[data-busy-show]").forEach((el) => (el.hidden = false));
  });
});

// A level picker in a skill row saves as soon as it changes, so its Save
// button is only needed without JavaScript.
document.querySelectorAll(".js-hide").forEach((button) => {
  button.hidden = true;
  const select = button.form.querySelector("select");
  if (select) select.addEventListener("change", () => button.form.requestSubmit());
});

// A page restored by the Back button keeps its disabled buttons and "building"
// state; load it fresh instead.
window.addEventListener("pageshow", (event) => {
  if (event.persisted) location.reload();
});
