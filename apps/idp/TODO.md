# TODO

## OIDC and OAuth Features

* Support `prompt` with the value `none` in the authorization request by immediately returning an error (since we always reauthenticate, and in this case we shouldn't)
* Support `nonce` in the authorization request (and all the way through ID token generation)
* Go through all the security considerations of the OAuth 2 spec and verify whether additional measures are needed

## Groups

Scopes, their claims and the values that users have are stored in the database, checked when a client asks for them, and included in the ID token. What is missing for services that need to distinguish kinds of users, such as a `groups` claim:

* A way to define scopes and claims beyond `openid`, `profile` and `email`
* A way to set the values of a user (see the CLI below)

## User Management CLI ❌

Expand the existing createuser command into a comprehensive user management tool:

* ❌ Rename `createuser` to `usermgmt` to reflect its broader purpose
* ❌ Add subcommands:
  * ❌ User Management:
    * ❌ `create` - Create a new user (existing functionality)
    * ❌ `delete` - Delete a user
    * ❌ `list` - List all users
    * ❌ `show` - Show details of a specific user
    * ❌ `set-password` - Change a user's password
  * ❌ Claim Management:
    * ❌ `set-claim` - Set a claim value for a user
    * ❌ `remove-claim` - Remove a claim value from a user
    * ❌ `list-claims` - List all claims for a user
  * ❌ Scope Management:
    * ❌ `create-scope` - Create a new scope
    * ❌ `delete-scope` - Delete a scope
    * ❌ `list-scopes` - List all scopes
    * ❌ `add-claim-to-scope` - Add a claim to a scope
    * ❌ `remove-claim-from-scope` - Remove a claim from a scope
    * ❌ `list-scope-claims` - List all claims for a scope
* ❌ Add common flags:
  * ❌ `--db` - Database file path
  * ❌ `--username` - Username for operations
  * ❌ `--json` - Output in JSON format
* ❌ Add proper error handling and validation
* ❌ Add documentation for each subcommand

## Misc Improvements

* Implement a `.well-known/change-password` endpoint as per <https://w3c.github.io/webappsec-change-password-url/> that can be used by password managers to automatically redirect and trigger a password change flow.
* we need to make the experience for registered users better: once the registration flow is complete and they log in they currently just land on the main page but there is no session and no indication that they are logged into their account. First of all we need sessions for the openidprovider and then we need to provide a different experience for logged in users where they can manage their account and see details about their account
