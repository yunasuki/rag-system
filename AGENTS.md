# Agent instructions

## Project context

This repository is a proof of concept for a retrieval-augmented generation
(RAG) system. It contains a local development environment and an initial Go
document-ingestion path. Retrieval, answer generation, and the frontend are
still to be implemented; do not claim those features exist.

## Working in this repository

- Inspect the relevant files and repository structure before making changes.
- Follow established patterns when they exist. For new patterns, prefer simple,
  well-documented choices that fit the project's current stack.
- Keep changes focused on the request. Do not introduce frameworks,
  dependencies, or infrastructure without a clear need.
- Update `README.md` when project setup, structure, or user-facing behavior
  changes.
- Do not invent commands or claim features are implemented unless the
  repository supports those claims.
- Never add credentials, API keys, or other secrets to source files or docs.
- Treat local `.env` files as sensitive: do not read, print, or copy their
  values into responses or tracked files. Use `.env.example` for documenting
  configuration, and verify `.env` files are ignored before staging changes.
- When code or tooling is added, run the most relevant available checks and
  report any that could not be run.
- Before starting a long-running application service for continued use, ask
  whether the user wants help starting and managing it or prefers to run it in
  their own terminal. Services started only for testing must be stopped when
  testing is complete unless the user explicitly asks to leave them running.
  Stop only processes started for the current task; do not stop services that
  were already running.

## AI assistant compatibility

These are shared instructions for AI coding assistants, including GitHub
Copilot and Claude Code. Keep provider-specific configuration in its
appropriate location; do not duplicate these instructions unless a tool
requires it.
