function currentOrRefresh(currentUser, refresh) {
  return currentUser || refresh();
}

module.exports = { currentOrRefresh };
