import { graphql } from '../graphql/generated'

/** A page of what a search finds: posts, comments and users by name, with the text around each match. */
export const SEARCH = graphql(`
  query Search($q: String!, $types: [SearchType!], $sort: SearchSort, $first: Int, $after: String) {
    search(q: $q, types: $types, sort: $sort, first: $first, after: $after) {
      totalCount
      edges {
        cursor
        highlights {
          field
          parts {
            text
            match
          }
        }
        node {
          __typename
          ... on Post {
            ...PostFields
          }
          ... on Comment {
            id
            text
            createdAt
            author {
              id
              name
            }
            post {
              id
              title
            }
          }
          ... on User {
            id
            name
            createdAt
          }
        }
      }
      pageInfo {
        ...PageInfoFields
      }
    }
  }
`)
