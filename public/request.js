const form = document.querySelector("#request-form");
const fieldset = form.querySelector("fieldset");
const button = form.querySelector("button");
const message = document.querySelector("#request-error");
let previous;

form.addEventListener("submit", async (event) => {
  event.preventDefault();
  if (fieldset.disabled) return;

  const fields = Object.fromEntries(new FormData(form));
  const payload = JSON.stringify(fields);
  if (previous?.payload !== payload) {
    previous = { payload, id: crypto.randomUUID() };
  }

  fieldset.disabled = true;
  button.textContent = "Sending…";
  message.textContent = "";
  try {
    const response = await fetch("/api/v1/repair-requests", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ ...fields, submissionId: previous.id }),
    });
    const result = await response.json();
    if (!response.ok) {
      message.textContent = Object.values(result.fields ?? {}).join(" ") || result.error;
      return;
    }

    document.querySelector("#reference").textContent = result.id;
    document.querySelector("#receipt").hidden = false;
    form.hidden = true;
  } catch {
    message.textContent = "Unable to send your request. Please try again.";
  } finally {
    fieldset.disabled = false;
    button.textContent = "Send request";
  }
});
