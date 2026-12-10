# Feature brief: personal notes

Add a Notes screen to the target application. A signed-in user can list and create their own notes. Follow the repository’s existing authentication, data access, migration, and UI conventions.

- Persist the author's ID, title, body, and creation time. Reject a blank title and display the newest notes first.
- Expose list and create operations. Scope both operations to the signed-in user and cover validation and user isolation in backend tests.
- Add a Notes view with a list, a create form, and empty, loading, and error states. Update the list after a successful save.
