// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

// Skills & Tools ST-28 (C-25 "Kernel layer" row): the start line that says
// which skill paths the platform kernel backend enforces and which only
// Omnipus itself checks. It lives in a cross-platform file so every
// platform's start can log the same sentence and its wording can be checked
// on any build.

// SeatbeltAppLevelOnlyMessage is logged once at start by the macOS Seatbelt
// backend: the kernel refuses gated skill folders only for the commands bash
// starts; Omnipus's own file tools and skill helper runs are refused by
// Omnipus alone.
const SeatbeltAppLevelOnlyMessage = "seatbelt: gated skill folders are refused by the kernel only for the commands bash starts; Omnipus's own file tools and skill helper runs are checked by Omnipus itself (app-level only on macOS)"
