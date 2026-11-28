# Google sign-in

"Continue with Google" lets people sign in or join with their Google account instead of a password. It is optional: without it, Kerdos works with email and password.

## What the screens do

| Server state | Sign-in and sign-up screens |
|---|---|
| `GOOGLE_CLIENT_ID` and `GOOGLE_CLIENT_SECRET` set | The button works. |
| Not set, development (`next dev`) | The button is shown **disabled**, with a hint naming the variables to set. |
| Not set, production (`next build` and `next start`) | The button and its "or with your email" divider are **not shown**. |

The account page follows the same idea: it says Google sign-in isn't set up instead of offering to link.

## Setting it up

1. In the [Google Cloud console](https://console.cloud.google.com/), open Google Auth Platform, register the app if asked, then go to Clients, choose Create client and pick Web application.
2. Under Authorized redirect URIs add the backend's callback, exactly: `http://localhost:8080/api/auth/google/callback`. It can take a few minutes to apply. In production use your backend's public address with the same path.
3. Copy the client ID and secret. The secret is shown only once.
4. While the app is in testing, add the team's Google accounts as test users (Audience page).
5. Put the values in `.env` and restart the backend:

```
GOOGLE_CLIENT_ID=<client id>.apps.googleusercontent.com
GOOGLE_CLIENT_SECRET=<client secret>
GOOGLE_REDIRECT_URI=http://localhost:8080/api/auth/google/callback
```

`GOOGLE_REDIRECT_URI` defaults to the local address above, so it only needs setting when the backend is somewhere else. It must match the console entry character for character.

## How it behaves

- It uses the authorization code flow with PKCE and asks only for name and email.
- A Google account with the same verified email as an existing account is linked to it.
- The first account on a new server is the owner. Everyone else joins by invitation; someone using Google with the invited, verified address can join without the link.
- A user can link or unlink Google on the account page. Unlinking needs a password first, so nobody locks themselves out.
- The Google Drive access used by the Sheets export is a separate consent (`drive.file`) with its own stored tokens (`KERDOS_TOKEN_KEY`).

## Troubleshooting

- **Button disabled in development:** the backend reports `google: false` from `GET /api/auth/status`. Check that `.env` has both the ID and the secret, and restart the backend.
- **`redirect_uri_mismatch` from Google:** the console entry and `GOOGLE_REDIRECT_URI` differ. Fix the console entry; Google can take a few minutes.
- **"Access blocked" while the app is in testing:** the Google account is not on the test users list.
