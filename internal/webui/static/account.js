(() => {
  "use strict";

  const page = document.body.dataset.accountPage;
  const signup = page === "signup";
  const googleButton = document.getElementById(signup ? "google-signup" : "google-signin");
  const googleNote = document.getElementById("google-note");
  const primaryError = document.getElementById(signup ? "signup-error" : "signin-error");
  const actionButtons = Array.from(document.querySelectorAll(".account-action"));
  let googleEnabled = false;
  let busy = false;

  for (const button of actionButtons) {
    const label = button.querySelector(".button-label");
    if (label) label.dataset.idleLabel = label.textContent;
  }

  function setBusy(isBusy, activeButton, message) {
    busy = isBusy;
    for (const button of actionButtons) {
      const label = button.querySelector(".button-label");
      if (label) label.textContent = isBusy && button === activeButton ? message : label.dataset.idleLabel;
      button.disabled = isBusy || (button === googleButton && !googleEnabled);
    }
  }

  async function request(url, body) {
    const controller = new AbortController();
    const timeout = window.setTimeout(() => controller.abort(), 15000);
    try {
      const options = { credentials: "same-origin", signal: controller.signal };
      if (body !== undefined) {
        options.method = "POST";
        options.headers = { "Content-Type": "application/json" };
        options.body = JSON.stringify(body);
      }
      const response = await fetch(url, options);
      let data = {};
      try { data = await response.json(); } catch (_) { /* A status-only response is still handled below. */ }
      if (!response.ok) {
        const error = new Error(typeof data.error === "string" ? data.error : "");
        error.status = response.status;
        throw error;
      }
      return data;
    } finally {
      window.clearTimeout(timeout);
    }
  }

  function displayRequestError(error, fallback) {
    if (error.status === 429) return "Too many attempts. Please wait and try again.";
    if (error.name === "AbortError") return "The request timed out. Check your connection and try again.";
    if (!error.status) return "Could not connect to the studio. Check your connection and try again.";
    return error.message || fallback;
  }

  function resetErrors(form) {
    for (const input of form.querySelectorAll("input")) {
      input.removeAttribute("aria-invalid");
      const error = document.getElementById(`${input.id}-error`);
      if (error) error.textContent = "";
    }
  }

  function fieldError(input, message) {
    input.setAttribute("aria-invalid", "true");
    const error = document.getElementById(`${input.id}-error`);
    if (error) error.textContent = message;
  }

  function focusFirstInvalid(form) {
    const invalid = form.querySelector('[aria-invalid="true"]');
    if (invalid) invalid.focus();
    return Boolean(invalid);
  }

  function validPassword(value) {
    const bytes = new TextEncoder().encode(value).length;
    return bytes >= 10 && bytes <= 200;
  }

  for (const form of document.querySelectorAll("form")) {
    form.addEventListener("input", (event) => {
      const input = event.target;
      if (!(input instanceof HTMLInputElement)) return;
      input.removeAttribute("aria-invalid");
      const error = document.getElementById(`${input.id}-error`);
      if (error) error.textContent = "";
    });
  }

  for (const toggle of document.querySelectorAll("[data-toggle-password]")) {
    toggle.addEventListener("click", () => {
      const input = document.getElementById(toggle.dataset.togglePassword);
      if (!input) return;
      const visible = input.type === "password";
      input.dataset.wasPassword = "true";
      input.type = visible ? "text" : "password";
      toggle.textContent = visible ? "Hide" : "Show";
      toggle.setAttribute("aria-pressed", String(visible));
      toggle.setAttribute("aria-label", `${visible ? "Hide" : "Show"} ${input.id.includes("confirm") ? "confirmed password" : input.id.includes("recovery") ? "new password" : "password"}`);
    });
  }

  // Returning from an external provider may restore this document from the
  // back/forward cache without rerunning its script or request cleanup.
  window.addEventListener("pageshow", (event) => {
    if (!event.persisted) return;
    for (const input of document.querySelectorAll('input[type="password"], input[data-was-password]')) input.value = "";
    for (const toggle of document.querySelectorAll("[data-toggle-password]")) {
      const input = document.getElementById(toggle.dataset.togglePassword);
      if (!input) continue;
      input.type = "password";
      toggle.textContent = "Show";
      toggle.setAttribute("aria-pressed", "false");
      toggle.setAttribute("aria-label", `Show ${input.id.includes("confirm") ? "confirmed password" : input.id.includes("recovery") ? "new password" : "password"}`);
    }
    setBusy(false);
  });

  const googleErrors = {
    cancelled: "Google sign-in was cancelled. You can try again or use your username.",
    invalid: "Google sign-in could not be verified. Please try again.",
    invite_required: "A valid invitation is needed to create an account. Ask the studio owner for a code.",
    unavailable: "Google sign-in is unavailable. Use your username or try again later."
  };
  const url = new URL(window.location.href);
  const googleError = url.searchParams.get("google_error");
  if (googleError) {
    primaryError.textContent = googleErrors[googleError] || "Google sign-in could not be completed. Please try again.";
    url.searchParams.delete("google_error");
    window.history.replaceState(null, "", url.pathname + url.search + url.hash);
  }

  request("/api/auth/options").then((options) => {
    googleEnabled = options.google_enabled === true;
    googleNote.textContent = googleEnabled ? "" : "Google sign-in isn’t configured for this studio.";
    googleButton.disabled = busy || !googleEnabled;
  }).catch(() => {
    googleEnabled = false;
    googleButton.disabled = true;
    googleNote.textContent = "Couldn’t check Google sign-in. Reload the page to try again.";
  });

  googleButton.addEventListener("click", async () => {
    if (busy || !googleEnabled) return;
    primaryError.textContent = "";
    const body = {};
    if (signup) {
      const form = document.getElementById("signup-form");
      const invite = document.getElementById("signup-invite");
      resetErrors(form);
      if (!invite.value.trim()) {
        fieldError(invite, "Enter your invitation code to continue.");
        invite.focus();
        return;
      }
      body.invite_code = invite.value.trim();
    }
    setBusy(true, googleButton, "Opening Google…");
    try {
      const result = await request("/api/auth/google/start", body);
      const destination = new URL(result.authorization_url);
      if (destination.origin !== "https://accounts.google.com") throw new Error("Google sign-in is unavailable. Try again later.");
      window.location.assign(destination.href);
    } catch (error) {
      primaryError.textContent = displayRequestError(error, "Google sign-in is unavailable. Try again later.");
      setBusy(false);
    }
  });

  if (signup) {
    const form = document.getElementById("signup-form");
    const invite = document.getElementById("signup-invite");
    const username = document.getElementById("signup-username");
    const password = document.getElementById("signup-password");
    const confirm = document.getElementById("signup-confirm");
    form.addEventListener("submit", async (event) => {
      event.preventDefault();
      if (busy) return;
      resetErrors(form);
      primaryError.textContent = "";
      if (!invite.value.trim()) fieldError(invite, "Enter your invitation code.");
      const normalizedUsername = username.value.trim().toLowerCase();
      username.value = normalizedUsername;
      if (!/^[a-z0-9][a-z0-9._-]{2,31}$/.test(normalizedUsername)) fieldError(username, "Use 3–32 letters, numbers, dots, underscores or hyphens; start with a letter or number.");
      if (!validPassword(password.value)) fieldError(password, "Use a password between 10 and 200 bytes.");
      if (!confirm.value || password.value !== confirm.value) fieldError(confirm, "The passwords do not match.");
      if (focusFirstInvalid(form)) return;
      const button = form.querySelector('button[type="submit"]');
      setBusy(true, button, "Creating account…");
      try {
        await request("/api/signup", { username: normalizedUsername, password: password.value, invite_code: invite.value.trim() });
        window.location.replace("/studio");
      } catch (error) {
        if (error.name === "AbortError" || !error.status) {
          primaryError.textContent = "We couldn’t confirm whether your account was created. Try signing in before submitting again.";
        } else if (error.status === 403) {
          primaryError.textContent = "The invitation could not be used. Ask the studio owner for a valid code.";
        } else if (error.status === 409) {
          primaryError.textContent = "That username is unavailable. Choose another one.";
        } else {
          primaryError.textContent = displayRequestError(error, "Couldn’t create the account. Please try again.");
        }
        setBusy(false);
      }
    });
  } else {
    const form = document.getElementById("signin-form");
    const username = document.getElementById("signin-username");
    const password = document.getElementById("signin-password");
    const signinPanel = document.getElementById("signin-panel");
    const recoveryPanel = document.getElementById("recovery-panel");
    const recoveryForm = document.getElementById("recovery-form");
    const recoveryUsername = document.getElementById("recovery-username");
    const recoveryCode = document.getElementById("recovery-code");
    const recoveryPassword = document.getElementById("recovery-password");
    const recoveryConfirm = document.getElementById("recovery-confirm");
    const recoveryError = document.getElementById("recovery-error");
    const status = document.getElementById("signin-status");
    document.getElementById("show-recovery").addEventListener("click", () => {
      if (busy) return;
      signinPanel.hidden = true;
      recoveryPanel.hidden = false;
      recoveryUsername.value = username.value.trim();
      recoveryUsername.focus();
    });
    document.getElementById("hide-recovery").addEventListener("click", () => {
      if (busy) return;
      recoveryPanel.hidden = true;
      signinPanel.hidden = false;
      recoveryError.textContent = "";
      username.focus();
    });
    form.addEventListener("submit", async (event) => {
      event.preventDefault();
      if (busy) return;
      resetErrors(form);
      primaryError.textContent = "";
      status.textContent = "";
      if (!username.value.trim()) fieldError(username, "Enter your username.");
      if (!password.value) fieldError(password, "Enter your password.");
      if (focusFirstInvalid(form)) return;
      const button = form.querySelector('button[type="submit"]');
      setBusy(true, button, "Signing in…");
      try {
        await request("/api/login", { username: username.value.trim(), password: password.value });
        window.location.replace("/studio");
      } catch (error) {
        primaryError.textContent = error.status === 401 ? "Invalid username or password." : displayRequestError(error, "Couldn’t sign in. Please try again.");
        if (error.status === 401) password.value = "";
        setBusy(false);
      }
    });
    recoveryForm.addEventListener("submit", async (event) => {
      event.preventDefault();
      if (busy) return;
      resetErrors(recoveryForm);
      recoveryError.textContent = "";
      if (!recoveryUsername.value.trim()) fieldError(recoveryUsername, "Enter your username.");
      if (!recoveryCode.value.trim()) fieldError(recoveryCode, "Enter your one-time code.");
      if (!validPassword(recoveryPassword.value)) fieldError(recoveryPassword, "Use a password between 10 and 200 bytes.");
      if (!recoveryConfirm.value || recoveryPassword.value !== recoveryConfirm.value) fieldError(recoveryConfirm, "The passwords do not match.");
      if (focusFirstInvalid(recoveryForm)) return;
      const button = recoveryForm.querySelector('button[type="submit"]');
      setBusy(true, button, "Setting password…");
      try {
        await request("/api/password/recover", { username: recoveryUsername.value.trim(), code: recoveryCode.value, new_password: recoveryPassword.value });
        username.value = recoveryUsername.value.trim();
        recoveryForm.reset();
        recoveryPanel.hidden = true;
        signinPanel.hidden = false;
        status.textContent = "Your password is set. Sign in to continue.";
        password.focus();
        setBusy(false);
      } catch (error) {
        recoveryError.textContent = displayRequestError(error, "Couldn’t set your password. Please try again.");
        setBusy(false);
      }
    });
  }
})();
