const form = document.querySelector("#request-form");
const fieldset = form.querySelector("fieldset");
const button = form.querySelector("button");
const message = document.querySelector("#request-error");
let previous;

// Browsers offer crypto.randomUUID only over HTTPS and on localhost, so build
// the same kind of ID by hand elsewhere rather than leave the form broken.
function newId() {
  if (crypto.randomUUID) return crypto.randomUUID();
  const bytes = crypto.getRandomValues(new Uint8Array(16));
  bytes[6] = (bytes[6] & 0x0f) | 0x40; // Version 4
  bytes[8] = (bytes[8] & 0x3f) | 0x80; // Standard variant
  const hex = Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
  return hex.replace(/^(.{8})(.{4})(.{4})(.{4})(.{12})$/, "$1-$2-$3-$4-$5");
}

form.addEventListener("submit", async (event) => {
  event.preventDefault();
  if (fieldset.disabled) return;

  const fields = Object.fromEntries(new FormData(form));
  fieldset.disabled = true;
  button.textContent = "Sending…";
  message.textContent = "";
  try {
    // An unchanged retry keeps its ID, so the server never saves it twice.
    const payload = JSON.stringify(fields);
    if (previous?.payload !== payload) previous = { payload, id: newId() };

    const response = await fetch("/api/v1/repair-requests", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ ...fields, submissionId: previous.id }),
      signal: AbortSignal.timeout?.(20000),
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
    message.textContent = "We couldn’t send your request. Please try again, or use the phone or email below.";
  } finally {
    fieldset.disabled = false;
    button.textContent = "Send request";
  }
});
