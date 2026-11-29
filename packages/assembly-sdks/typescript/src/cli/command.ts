#!/usr/bin/env node
import * as process from "node:process";
import { runCli } from "./run.js";

void runCli(process.argv.slice(2));
