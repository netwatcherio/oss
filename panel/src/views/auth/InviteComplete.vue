<script lang="ts" setup>
import { reactive, onMounted, computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import Loader from '@/components/Loader.vue'
import AuthLayout from '@/components/AuthLayout.vue'
import { getSession, setSession, clearSession } from '@/session'
import { acceptInvite, completeInvite, getInvite, type InviteFailure, type InviteInfo } from '@/services/inviteService'

const route = useRoute()
const router = useRouter()

const state = reactive({
  loading: true,
  submitting: false,
  error: '',
  expired: false,
  alreadyUsed: false,
  notFound: false,
  /** Signed in as an account the invite was not sent to. */
  wrongAccount: false,
  signedInAs: '',
  info: null as InviteInfo | null,
  form: {
    name: '',
    password: '',
    confirmPassword: ''
  }
})

const token = computed(() => route.params.token as string)

/** Where sign-in sends the person back to, so the invite is accepted afterwards. */
const loginLink = computed(() => ({ path: '/auth/login', query: { redirect: route.fullPath } }))

const passwordsMatch = computed(() => {
  return state.form.password === state.form.confirmPassword
})

const canSubmit = computed(() => {
  return (
    state.form.name.trim().length > 0 &&
    state.form.password.length >= 8 &&
    passwordsMatch.value &&
    !state.submitting
  )
})

function showFailure(reason: InviteFailure, message: string) {
  if (reason === 'not_found') state.notFound = true
  else if (reason === 'expired') state.expired = true
  else if (reason === 'used') state.alreadyUsed = true
  else if (reason === 'account_exists' && state.info) state.info.account_exists = true
  else state.error = message
}

async function load() {
  state.loading = true
  state.error = ''

  const res = await getInvite(token.value)
  if (!res.ok) {
    showFailure(res.reason, res.message)
    state.loading = false
    return
  }
  state.info = res.data

  // Already signed in: accept straight away instead of asking for a sign-up.
  const session = getSession()
  if (session?.token) {
    const accepted = await acceptInvite(token.value, session.token)
    if (accepted.ok) {
      router.replace(`/workspaces/${accepted.data.workspace_id}`)
      return
    }
    if (accepted.reason === 'email_mismatch') {
      state.wrongAccount = true
      state.signedInAs = session.user?.email || ''
    } else if (accepted.reason === 'signed_out') {
      clearSession()
    } else {
      // The sign-up form is no use to someone who is signed in; show the
      // error with a retry instead.
      state.info = null
      showFailure(accepted.reason, accepted.message)
    }
  }
  state.loading = false
}

function switchAccount() {
  clearSession()
  router.push(loginLink.value)
}

async function submit(e: Event) {
  e.preventDefault()

  if (!canSubmit.value) return

  state.submitting = true
  state.error = ''

  const res = await completeInvite(token.value, state.form.name.trim(), state.form.password)
  state.submitting = false
  if (!res.ok) {
    showFailure(res.reason, res.message)
    return
  }
  setSession({ token: res.data.token, user: res.data.user })
  router.push(`/workspaces/${res.data.workspace_id}`)
}

onMounted(load)
</script>

<template>
  <AuthLayout>
    <!-- Loading state -->
    <div v-if="state.loading" class="text-center py-5">
      <Loader large />
      <p class="mt-3 text-muted">Validating invite...</p>
    </div>

    <!-- Error: Not found -->
    <div v-else-if="state.notFound" class="card">
      <div class="card-body text-center py-5">
        <div class="status-icon status-error">
          <i class="bi bi-x-circle"></i>
        </div>
        <h3 class="mt-3">Invalid invite link</h3>
        <p class="text-muted">This invite link is not valid or has been withdrawn. Ask a workspace admin to send a new one.</p>
        <router-link to="/auth/login" class="btn btn-primary mt-3">Go to login</router-link>
      </div>
    </div>

    <!-- Error: Expired -->
    <div v-else-if="state.expired" class="card">
      <div class="card-body text-center py-5">
        <div class="status-icon status-warning">
          <i class="bi bi-clock-history"></i>
        </div>
        <h3 class="mt-3">Invite expired</h3>
        <p class="text-muted">This invite link has expired. Please ask for a new invitation.</p>
        <router-link to="/auth/login" class="btn btn-primary mt-3">Go to login</router-link>
      </div>
    </div>

    <!-- Error: Already used -->
    <div v-else-if="state.alreadyUsed" class="card">
      <div class="card-body text-center py-5">
        <div class="status-icon status-success">
          <i class="bi bi-check-circle"></i>
        </div>
        <h3 class="mt-3">Invite already accepted</h3>
        <p class="text-muted">This invite has already been accepted. Sign in to open the workspace.</p>
        <router-link to="/auth/login" class="btn btn-primary mt-3">Go to login</router-link>
      </div>
    </div>

    <!-- Signed in as a different account -->
    <div v-else-if="state.wrongAccount && state.info" class="card">
      <div class="card-body text-center py-5">
        <div class="status-icon status-warning">
          <i class="bi bi-person-exclamation"></i>
        </div>
        <h3 class="mt-3">This invite is for another account</h3>
        <p class="text-muted">
          The invite to {{ state.info.workspace_name }} was sent to <strong>{{ state.info.email }}</strong><template v-if="state.signedInAs">,
          and you are signed in as <strong>{{ state.signedInAs }}</strong></template>.
        </p>
        <div class="d-flex justify-content-center gap-2 mt-3">
          <router-link to="/" class="btn btn-outline-secondary">Stay signed in</router-link>
          <button type="button" class="btn btn-primary" @click="switchAccount">Sign in as {{ state.info.email }}</button>
        </div>
      </div>
    </div>

    <!-- The invited address already has an account -->
    <div v-else-if="state.info?.account_exists && !state.error" class="card">
      <div class="card-body text-center py-5">
        <div class="status-icon status-success">
          <i class="bi bi-envelope-check"></i>
        </div>
        <h3 class="mt-3">Join {{ state.info.workspace_name }}</h3>
        <p class="text-muted">
          <strong>{{ state.info.email }}</strong> already has a NetWatcher account. Sign in and you will be added to the workspace.
        </p>
        <router-link :to="loginLink" class="btn btn-primary mt-3">Sign in to accept</router-link>
      </div>
    </div>

    <!-- Success: Show form -->
    <div v-else-if="state.info" class="card">
      <div class="card-body">
        <div class="d-flex align-items-end justify-content-between gap-2 mb-3">
          <h2 class="auth-title mb-0">Join {{ state.info.workspace_name }}</h2>
          <span class="auth-subtext">
            Invited as <strong>{{ state.info.email }}</strong>
          </span>
        </div>

        <p class="text-muted small mb-3">
          Complete your registration to join this workspace.
        </p>

        <form @submit="submit">
          <div class="form-floating mb-3">
            <input
              id="name"
              v-model="state.form.name"
              type="text"
              class="form-control"
              placeholder="Your name"
              required
              autocomplete="name"
            />
            <label for="name">Display name</label>
          </div>

          <div class="form-floating mb-3">
            <input
              id="password"
              v-model="state.form.password"
              type="password"
              class="form-control"
              :class="{ 'is-invalid': state.form.password && state.form.password.length < 8 }"
              placeholder="Password"
              required
              minlength="8"
              autocomplete="new-password"
            />
            <label for="password">Password</label>
            <div class="form-text" v-if="!state.form.password">
              Must be at least 8 characters
            </div>
            <div class="invalid-feedback" v-if="state.form.password && state.form.password.length < 8">
              Password must be at least 8 characters
            </div>
          </div>

          <div class="form-floating mb-3">
            <input
              id="confirmPassword"
              v-model="state.form.confirmPassword"
              type="password"
              class="form-control"
              :class="{ 'is-invalid': state.form.confirmPassword && !passwordsMatch }"
              placeholder="Confirm password"
              required
              autocomplete="new-password"
            />
            <label for="confirmPassword">Confirm password</label>
            <div class="invalid-feedback" v-if="state.form.confirmPassword && !passwordsMatch">
              Passwords do not match
            </div>
          </div>

          <!-- Error message -->
          <div v-if="state.error" class="error-message mb-3">
            <i class="bi bi-exclamation-triangle me-2"></i>
            {{ state.error }}
          </div>

          <div class="d-flex align-items-center justify-content-between">
            <router-link :to="loginLink" class="auth-link">
              Already have an account?
            </router-link>

            <div class="d-flex align-items-center gap-3">
              <Loader v-if="state.submitting" inverse />
              <button
                type="submit"
                class="btn btn-primary btn-lg px-4"
                :disabled="!canSubmit"
              >
                Complete registration
              </button>
            </div>
          </div>
        </form>
      </div>
    </div>

    <!-- Generic error -->
    <div v-else-if="state.error" class="card">
      <div class="card-body">
        <div class="error-message">
          <i class="bi bi-exclamation-triangle me-2"></i>
          {{ state.error }}
        </div>
        <button type="button" class="btn btn-outline-secondary mt-3" @click="load">Try again</button>
      </div>
    </div>
  </AuthLayout>
</template>

<style scoped>
.auth-title {
  font-size: 1.5rem;
  font-weight: 600;
}

.auth-subtext {
  font-size: 0.875rem;
  color: var(--bs-secondary-color);
}

.auth-link {
  font-size: 0.875rem;
  font-weight: 500;
  text-decoration: none;
  opacity: 0.8;
  transition: opacity 0.2s;
}

.auth-link:hover {
  opacity: 1;
}

.status-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 4rem;
  height: 4rem;
  border-radius: 50%;
  font-size: 2rem;
}

.status-error {
  background: rgba(239, 68, 68, 0.15);
  color: #ef4444;
}

.status-warning {
  background: rgba(234, 179, 8, 0.15);
  color: #eab308;
}

.status-success {
  background: rgba(34, 197, 94, 0.15);
  color: #22c55e;
}
</style>
