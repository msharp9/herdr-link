// Package link connects herdr-cores on one person's computers over Tailscale, without SSH keys.
//
// A [Server] speaks SSH on the computer's Tailscale address. Before the SSH handshake it asks
// Tailscale who is calling and admits only the same user's other, untagged devices, so no key or
// password is involved. A [Client] runs one command on another computer through its server, with
// its own standard input and output, which is how herdr reaches that computer.
package link
