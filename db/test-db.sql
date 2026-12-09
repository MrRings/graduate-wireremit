-- Creates an empty database for the automated tests, next to the main one.
--
-- The API tests drop and recreate every table before each test. Giving them
-- their own database means running the tests never wipes the data you are
-- looking at in the main database.
CREATE DATABASE wiremit_test;
