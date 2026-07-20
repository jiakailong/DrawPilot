function createSingleFlight(operation) {
  let inFlight = null;

  return (...args) => {
    if (inFlight) return inFlight;

    try {
      inFlight = Promise.resolve(operation(...args));
    } catch (error) {
      inFlight = Promise.reject(error);
    }

    inFlight.then(
      () => { inFlight = null; },
      () => { inFlight = null; },
    );
    return inFlight;
  };
}

module.exports = { createSingleFlight };
