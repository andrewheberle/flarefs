// Package userdir finds the folders the client keeps a user's files in.
//
// On Windows it asks the shell for the process token's known folders, rather
// than reading %LocalAppData% and %AppData% as the os package does. A client
// started by the WinFsp Launcher runs with the user's token but SYSTEM's
// environment, where those variables name the system profile (ADR 0032).
// Elsewhere it uses the os package, and the XDG folder for state, which that
// lacks.
package userdir
