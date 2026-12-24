// Stops a form with a new password from being sent when the two entries differ.
// The form is missing on the pages that report success.
const confirmation = document.getElementById("confirmPassword");

confirmation?.form.addEventListener("submit", (event) => {
  if (document.getElementById("password").value !== confirmation.value) {
    event.preventDefault();
    alert("Passwords do not match");
  }
});
