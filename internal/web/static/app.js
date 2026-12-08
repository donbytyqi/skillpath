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
  });
});
