// Call before builds, temporary files, or Electron imports in visible test entry points.
module.exports = function requireWindowTests() {
  if (process.env.HEARTH_RUN_WINDOW_TESTS === '1') return;
  console.log(
    'SKIPPED: visible window automation is opt-in. Set HEARTH_RUN_WINDOW_TESTS=1 to run this entry.',
  );
  process.exit(0);
};
